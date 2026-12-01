package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"media-service/internal/admin"
	"media-service/internal/db"
)

// readPassword reads one line from stdin (pipe it, or type it: e.g. `read -rs P; echo "$P" | mediactl …`).
func readPassword() (string, error) {
	fmt.Fprint(os.Stderr, "password (min 12 chars, read from stdin): ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("read password: %w", err)
	}
	fmt.Fprintln(os.Stderr)
	return strings.TrimRight(line, "\r\n"), nil
}

func cmdAdmin(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: mediactl admin create|list|unlock|reset-2fa|set-password")
	}
	q, closeDB, err := openQueries(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	fs := flag.NewFlagSet("admin", flag.ContinueOnError)
	email := fs.String("email", "", "admin email")
	name := fs.String("name", "", "display name")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	e := strings.ToLower(strings.TrimSpace(*email))
	switch args[0] {
	case "create", "set-password":
		if !strings.Contains(e, "@") || len(e) > 254 {
			return errors.New("--email is required")
		}
		pw, err := readPassword()
		if err != nil {
			return err
		}
		if err := admin.CheckPolicy(pw); err != nil {
			return err
		}
		h, err := admin.HashPassword(pw)
		if err != nil {
			return err
		}
		if args[0] == "create" {
			// The CLI bootstraps platform admins; tenant users are invited from the admin UI.
			a, err := q.CreateAdmin(ctx, db.CreateAdminParams{Email: e, Name: *name, PasswordHash: &h, Role: admin.RolePlatformAdmin})
			if err != nil {
				return fmt.Errorf("create admin: %w", err)
			}
			fmt.Printf("admin %s created (id %s). Sign in at /admin/login and enable 2FA under Account.\n", a.Email, a.ID)
			return nil
		}
		a, err := q.GetAdminByEmail(ctx, e)
		if err != nil {
			return fmt.Errorf("no admin %s", e)
		}
		if err := q.SetAdminPassword(ctx, db.SetAdminPasswordParams{ID: a.ID, PasswordHash: &h}); err != nil {
			return err
		}
		if err := q.DeleteAdminSessionsForAdmin(ctx, a.ID); err != nil {
			return err
		}
		fmt.Println("password changed; existing sessions signed out")
		return nil
	case "list":
		as, err := q.ListAdmins(ctx, nil)
		if err != nil {
			return err
		}
		for _, a := range as {
			locked := ""
			if a.LockedUntil != nil {
				locked = " locked-until=" + a.LockedUntil.Format("2006-01-02T15:04:05Z07:00")
			}
			tenant := "-"
			if a.TenantID != nil {
				tenant = *a.TenantID
			}
			fmt.Printf("%s  %-30s role=%s tenant=%s 2fa=%v failures=%d%s\n", a.ID, a.Email, a.Role, tenant, a.TotpEnabled, a.FailedLogins, locked)
		}
		return nil
	case "unlock":
		n, err := q.UnlockAdmin(ctx, e)
		if err != nil || n == 0 {
			return fmt.Errorf("no admin %s", e)
		}
		fmt.Println("unlocked")
		return nil
	case "reset-2fa":
		n, err := q.ResetAdminTOTPByEmail(ctx, e)
		if err != nil || n == 0 {
			return fmt.Errorf("no admin %s", e)
		}
		a, _ := q.GetAdminByEmail(ctx, e)
		_ = q.DeleteAdminSessionsForAdmin(ctx, a.ID)
		fmt.Println("2FA removed; the admin must enrol again")
		return nil
	default:
		return fmt.Errorf("unknown admin action %q", args[0])
	}
}
