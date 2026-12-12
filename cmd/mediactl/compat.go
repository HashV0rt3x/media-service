package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"

	"media-service/internal/auth"
	"media-service/internal/db"
)

// cliActor names the operator in the audit log ("mediactl (cli: <os user>)").
func cliActor() string {
	name := "unknown"
	if u, err := user.Current(); err == nil && u.Username != "" {
		name = u.Username
	}
	return "mediactl (cli: " + name + ")"
}

// auditCLI records an operator action taken with mediactl in the same audit log as the panel.
func auditCLI(ctx context.Context, q *db.Queries, tenantID, action, targetType, targetID string, details map[string]any) error {
	b, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("audit details: %w", err)
	}
	tid := tenantID
	if err := q.InsertAudit(ctx, db.InsertAuditParams{
		AdminEmail: cliActor(), TenantID: &tid, Action: action, TargetType: targetType,
		TargetID: targetID, Details: b, Success: true, Ip: "cli",
	}); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// cmdCompatToken manages tokens for the Kinescope-compatible API (docs/kinescope-compat).
func cmdCompatToken(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: mediactl compat-token create|list|revoke")
	}
	fs := flag.NewFlagSet("compat-token", flag.ContinueOnError)
	tenantID := fs.String("tenant", "", "tenant id")
	name := fs.String("name", "", "token name/description")
	scopes := fs.String("scopes", "read,write,delete", "comma-separated: read, write, delete")
	id := fs.String("id", "", "token id (revoke)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	q, closeDB, err := openQueries(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	switch args[0] {
	case "create":
		if *tenantID == "" {
			return errors.New("--tenant is required")
		}
		if len(*name) > 200 {
			return errors.New("--name is longer than 200 characters")
		}
		sc, err := auth.NormalizeCompatScopes(splitList(*scopes))
		if err != nil {
			return err
		}
		if _, err := q.GetTenant(ctx, *tenantID); err != nil {
			return fmt.Errorf("tenant %s: %w", *tenantID, err)
		}
		tok, hash, err := auth.NewCompatToken()
		if err != nil {
			return err
		}
		row, err := q.CreateCompatToken(ctx, db.CreateCompatTokenParams{
			TenantID: *tenantID, Name: *name, TokenHash: hash, Scopes: sc, CreatedBy: cliActor(),
		})
		if err != nil {
			return fmt.Errorf("create compat token: %w", err)
		}
		if err := auditCLI(ctx, q, row.TenantID, "compat_token.create", "compat_token", row.ID,
			map[string]any{"name": row.Name, "scopes": row.Scopes}); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Store this token now; it cannot be shown again.")
		return printJSON(map[string]any{"id": row.ID, "tenant_id": row.TenantID, "name": row.Name, "scopes": row.Scopes, "token": tok})
	case "list":
		var tid *string
		if *tenantID != "" {
			tid = tenantID
		}
		rows, err := q.ListCompatTokens(ctx, tid)
		if err != nil {
			return err
		}
		type view struct {
			ID, TenantID, Tenant, Name, CreatedBy string
			Scopes                                []string
			CreatedAt, LastUsedAt, RevokedAt      any
		}
		out := make([]view, 0, len(rows))
		for _, r := range rows {
			out = append(out, view{ID: r.ID, TenantID: r.TenantID, Tenant: r.TenantName, Name: r.Name, CreatedBy: r.CreatedBy,
				Scopes: r.Scopes, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, RevokedAt: r.RevokedAt})
		}
		return printJSON(out)
	case "revoke":
		row, err := q.GetCompatToken(ctx, *id)
		if err != nil {
			return fmt.Errorf("compat token %s: %w", *id, err)
		}
		n, err := q.RevokeCompatToken(ctx, *id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("no active token with that id")
		}
		if err := auditCLI(ctx, q, row.TenantID, "compat_token.revoke", "compat_token", row.ID,
			map[string]any{"name": row.Name}); err != nil {
			return err
		}
		fmt.Println("revoked")
		return nil
	default:
		return fmt.Errorf("unknown compat-token action %q", args[0])
	}
}

// cmdTenantSetCompat sets the per-tenant compatibility switches (decisions D2, D6, D7); flags
// that are not given keep their value (use --flag=false to turn one off).
func cmdTenantSetCompat(ctx context.Context, q *db.Queries, args []string) error {
	fs := flag.NewFlagSet("tenant set-compat", flag.ContinueOnError)
	id := fs.String("id", "", "tenant id")
	strict := fs.Bool("strict-done", false, `report "processing" until every quality is ready`)
	stable := fs.Bool("stable-hls-link", false, "hls_link is a stable redirecting URL (see ADR 0013)")
	tokenless := fs.Bool("tokenless-embed", false, "player pages on the compat player host play without a signed token (see ADR 0013)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return errors.New("--id is required")
	}
	cur, err := q.GetTenant(ctx, *id)
	if err != nil {
		return fmt.Errorf("tenant %s: %w", *id, err)
	}
	// only the flags given change; the others keep their current value
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["strict-done"] {
		*strict = cur.CompatStrictDone
	}
	if !set["stable-hls-link"] {
		*stable = cur.CompatStableHlsLink
	}
	if !set["tokenless-embed"] {
		*tokenless = cur.CompatTokenlessEmbed
	}
	t, err := q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: *id, CompatStrictDone: *strict, CompatStableHlsLink: *stable,
		CompatTokenlessEmbed: *tokenless})
	if err != nil {
		return fmt.Errorf("set compat settings: %w", err)
	}
	if err := auditCLI(ctx, q, t.ID, "tenant.compat", "tenant", t.ID,
		map[string]any{"compat_strict_done": *strict, "compat_stable_hls_link": *stable, "compat_tokenless_embed": *tokenless}); err != nil {
		return err
	}
	return printJSON(map[string]any{"id": t.ID, "compat_strict_done": t.CompatStrictDone, "compat_stable_hls_link": t.CompatStableHlsLink,
		"compat_tokenless_embed": t.CompatTokenlessEmbed})
}

// cmdTenantSetHLSLock turns a tenant's HLS origin lock on or off (Phase 18, ADR 0018), audited
// like the panel's switch. Also the operator's way to turn it off quickly from the server.
func cmdTenantSetHLSLock(ctx context.Context, q *db.Queries, args []string) error {
	fs := flag.NewFlagSet("tenant set-hls-lock", flag.ContinueOnError)
	id := fs.String("id", "", "tenant id")
	on := fs.Bool("on", false, "lock the tenant's HLS links to our player pages")
	off := fs.Bool("off", false, "open links again (the default)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id == "" || *on == *off {
		return errors.New("usage: mediactl tenant set-hls-lock --id ID --on|--off")
	}
	prev, err := q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: *id, HlsOriginLock: *on})
	if err != nil {
		return fmt.Errorf("tenant %s: %w", *id, err)
	}
	if err := auditCLI(ctx, q, *id, "tenant.hls_origin_lock", "tenant", *id, map[string]any{"from": prev, "to": *on}); err != nil {
		return err
	}
	return printJSON(map[string]any{"id": *id, "hls_origin_lock": *on, "previous": prev})
}
