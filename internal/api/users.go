// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gerrowadat/andante/internal/api/gen"
	"github.com/gerrowadat/andante/internal/password"
	"github.com/gerrowadat/andante/internal/store"
	"github.com/gerrowadat/andante/internal/store/db"
	"github.com/gerrowadat/andante/internal/theme"
	"github.com/gerrowadat/andante/pkg/client"
)

func userToAPI(u db.User) (client.User, error) {
	return client.User{
		ID: u.ID, Name: u.Name, Role: client.UserRole(u.Role), CreatedAt: u.CreatedAt, DisabledAt: nullableValue(u.DisabledAt),
		InvitedBy: u.InvitedBy, Theme: u.Theme,
	}, nil
}

func userError(id int64, err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return notFound("user", id)
	case errors.Is(err, store.ErrLastAdmin):
		return newProblem(http.StatusConflict, problemConflict, "that would leave no active admin")
	case errors.Is(err, store.ErrDeleteSelf):
		return newProblem(http.StatusConflict, problemConflict, "you can't delete yourself")
	}
	return err
}

func (h *handler) ListUsers(ctx context.Context, r gen.ListUsersRequestObject) (gen.ListUsersResponseObject, error) {
	if !actorOf(ctx).Admin {
		return nil, forbidden("only an admin can list users")
	}
	p, err := parsePage(r.Params.Cursor, r.Params.Limit, 0)
	if err != nil {
		return nil, err
	}
	rows, err := h.store.ListUsers(ctx, p.after, p.fetchLimit())
	if err != nil {
		return nil, err
	}
	key := func(u db.User) int64 { return u.ID }
	result, err := paginate(p, "/users", rows, key, userToAPI)
	if err != nil {
		return nil, err
	}
	return gen.ListUsers200JSONResponse{
		Body:    client.UserList{Items: result.items, Next: result.next},
		Headers: gen.ListUsers200ResponseHeaders{Link: result.link},
	}, nil
}

func (h *handler) UpdateUser(ctx context.Context, r gen.UpdateUserRequestObject) (gen.UpdateUserResponseObject, error) {
	if !actorOf(ctx).Admin {
		return nil, forbidden("only an admin can change a user")
	}
	change := store.UserChange{Disabled: r.Body.Disabled}
	if r.Body.Role != nil {
		role := string(*r.Body.Role)
		change.Role = &role
	}
	updated, err := h.store.UpdateUser(ctx, r.ID, change, time.Now())
	if err != nil {
		return nil, userError(r.ID, err)
	}
	h.audit(ctx, "user.changed", updated.Name)
	body, err := userToAPI(updated)
	if err != nil {
		return nil, err
	}
	return gen.UpdateUser200JSONResponse(body), nil
}

func (h *handler) DeleteUser(ctx context.Context, r gen.DeleteUserRequestObject) (gen.DeleteUserResponseObject, error) {
	actor := actorOf(ctx)
	if !actor.Admin {
		return nil, forbidden("only an admin can delete a user")
	}
	user, err := h.store.GetUser(ctx, r.ID)
	if err != nil {
		return nil, userError(r.ID, err)
	}
	if err := h.store.DeleteUser(ctx, actor, r.ID); err != nil {
		return nil, userError(r.ID, err)
	}
	h.audit(ctx, "user.deleted", user.Name)
	return gen.DeleteUser204Response{}, nil
}

func (h *handler) settings(ctx context.Context) (client.Settings, error) {
	on, err := h.store.RequireTOTP(ctx)
	if err != nil {
		return client.Settings{}, err
	}
	invites, err := h.store.GetInviteSettings(ctx)
	if err != nil {
		return client.Settings{}, err
	}
	sources, err := h.store.GetSourceSettings(ctx)
	if err != nil {
		return client.Settings{}, err
	}
	policy, err := h.store.GetPasswordPolicy(ctx)
	if err != nil {
		return client.Settings{}, err
	}
	current, err := h.store.GetTheme(ctx)
	if err != nil {
		return client.Settings{}, err
	}
	themes := theme.MustBuiltin().All()
	body := client.Settings{
		RequireTwoFactor: on, WhoCanInvite: client.WhoCanInvite(invites.Who), InviteLimit: invites.Limit,
		WhoCanAddSources: client.WhoCanAddSources(sources.Who), SourceLimit: sources.Limit,
		PasswordMinLength: int32(policy.MinLength), PasswordNonLetters: int32(policy.NonLetters), //nolint:gosec // Validated.
		PasswordClasses: int32(policy.Classes), //nolint:gosec // Validated.
		Theme:           current,
		Themes:          make([]client.Theme, len(themes)),
	}
	for i, t := range themes {
		body.Themes[i] = client.Theme{Name: t.Name, Description: t.Description}
	}
	return body, nil
}

func (h *handler) GetSettings(ctx context.Context, _ gen.GetSettingsRequestObject) (gen.GetSettingsResponseObject, error) {
	if !actorOf(ctx).Admin {
		return nil, forbidden("only an admin can read the settings")
	}
	body, err := h.settings(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetSettings200JSONResponse(body), nil
}

func (h *handler) UpdateSettings(ctx context.Context, r gen.UpdateSettingsRequestObject) (gen.UpdateSettingsResponseObject, error) {
	if !actorOf(ctx).Admin {
		return nil, forbidden("only an admin can change the settings")
	}
	if on := r.Body.RequireTwoFactor; on != nil {
		if err := h.store.SetRequireTOTP(ctx, *on); err != nil {
			return nil, err
		}
		what := "two-factor.optional"
		if *on {
			what = "two-factor.required"
		}
		h.audit(ctx, "settings.changed", what)
	}
	if r.Body.WhoCanInvite != nil || r.Body.InviteLimit != nil {
		var who *string
		if r.Body.WhoCanInvite != nil {
			w := string(*r.Body.WhoCanInvite)
			who = &w
		}
		if err := h.store.SetInviteSettings(ctx, who, r.Body.InviteLimit); err != nil {
			return nil, err
		}
		if who != nil {
			h.audit(ctx, "settings.changed", "invites."+*who)
		}
		if l := r.Body.InviteLimit; l != nil {
			h.audit(ctx, "settings.changed", fmt.Sprintf("invite-limit.%d", *l))
		}
	}
	if r.Body.WhoCanAddSources != nil || r.Body.SourceLimit != nil {
		var who *string
		if r.Body.WhoCanAddSources != nil {
			w := string(*r.Body.WhoCanAddSources)
			who = &w
		}
		if err := h.store.SetSourceSettings(ctx, who, r.Body.SourceLimit); err != nil {
			return nil, err
		}
		if who != nil {
			h.audit(ctx, "settings.changed", "sources."+*who)
		}
		if l := r.Body.SourceLimit; l != nil {
			h.audit(ctx, "settings.changed", fmt.Sprintf("source-limit.%d", *l))
		}
	}
	change := store.PolicyChange{MinLength: r.Body.PasswordMinLength, NonLetters: r.Body.PasswordNonLetters, Classes: r.Body.PasswordClasses}
	if change != (store.PolicyChange{}) {
		err := h.store.SetPasswordPolicy(ctx, change)
		if errors.Is(err, password.ErrBadPolicy) {
			return nil, invalidRequest(err.Error())
		}
		if err != nil {
			return nil, err
		}
		for _, c := range []struct {
			name string
			to   *int32
		}{{"password-min-length", change.MinLength}, {"password-non-letters", change.NonLetters}, {"password-classes", change.Classes}} {
			if c.to != nil {
				h.audit(ctx, "settings.changed", fmt.Sprintf("%s.%d", c.name, *c.to))
			}
		}
	}
	if name := r.Body.Theme; name != nil {
		if _, ok := theme.MustBuiltin().Lookup(*name); !ok {
			return nil, invalidRequest(fmt.Sprintf("there's no theme called %q", *name))
		}
		if err := h.store.SetTheme(ctx, *name); err != nil {
			return nil, err
		}
		h.audit(ctx, "settings.changed", "theme."+*name)
	}
	body, err := h.settings(ctx)
	if err != nil {
		return nil, err
	}
	return gen.UpdateSettings200JSONResponse(body), nil
}
