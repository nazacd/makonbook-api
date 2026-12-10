package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/platform/config"
)

const adminUsage = `
  admin find <name>         search HolliHop staff, to get the id for grant
  admin offices             list branches (ids and names)
  admin list                who can use the admin panel, and as what
  admin grant employee|teacher <id> --role ceo|it|manager|methodist|examiner
  admin grant employee|teacher <id> --role admin --offices NOVZA,MINOR
                            give panel access as that role, or change it (an admin
                            sees only the branches listed, names or ids); the only
                            way to make a CEO or an IT moderator
  admin revoke employee|teacher|account <id>
                            take it away (their sessions end at once; an account
                            is deleted with it)
  admin account create <username> "<name>" --role <role> [--offices NOVZA,MINOR]
                            a SATMAKON account for someone HolliHop doesn't list:
                            prints a one-time link (48 hours) where they choose
                            their password; grant account <id> changes its role
  admin account link <username>
                            a new link, for a forgotten password
`

func validAdminArgs(args []string) bool {
	switch {
	case len(args) == 2 && (args[1] == "offices" || args[1] == "list"):
		return true
	case len(args) >= 3 && args[1] == "find":
		return true
	case len(args) == 4 && args[1] == "revoke":
		return memberType(args[2]) != "" && isID(args[3])
	case len(args) == 4 && args[1] == "account" && args[2] == "link":
		return args[3] != ""
	case len(args) == 7 && args[1] == "account" && args[2] == "create" && args[5] == "--role":
		role := admin.Role(args[6])
		return args[3] != "" && strings.TrimSpace(args[4]) != "" && role.Valid() && !role.Branched()
	case len(args) == 9 && args[1] == "account" && args[2] == "create" && args[5] == "--role" && args[7] == "--offices":
		return args[3] != "" && strings.TrimSpace(args[4]) != "" && admin.Role(args[6]).Branched() && args[8] != ""
	case len(args) == 6 && args[1] == "grant" && args[4] == "--role":
		role := admin.Role(args[5])
		return memberType(args[2]) != "" && isID(args[3]) && role.Valid() && !role.Branched()
	case len(args) == 8 && args[1] == "grant" && args[4] == "--role" && args[6] == "--offices":
		return memberType(args[2]) != "" && isID(args[3]) && admin.Role(args[5]).Branched() && args[7] != ""
	}
	return false
}

// roleNames are the roles as the panel names them.
var roleNames = map[admin.Role]string{
	admin.RoleCEO: "CEO", admin.RoleIT: "IT moderator", admin.RoleManager: "Manager", admin.RoleAdmin: "Admin",
	admin.RoleMethodist: "Methodist", admin.RoleExaminer: "Examiner",
}

func memberType(s string) string {
	switch strings.ToLower(s) {
	case "employee":
		return admin.TypeEmployee
	case "teacher":
		return admin.TypeTeacher
	case "account":
		return admin.TypeAccount
	}
	return ""
}

func isID(s string) bool {
	n, err := strconv.ParseInt(s, 10, 32)
	return err == nil && n > 0
}

func runAdmin(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	if args[1] == "find" {
		if cfg.HolliHopBaseURL == "" || cfg.HolliHopAuthKey == "" {
			return errors.New("HOLLIHOP_BASE_URL and HOLLIHOP_AUTHKEY are required")
		}
		found, err := hollihop.New(cfg.HolliHopBaseURL, cfg.HolliHopAuthKey).FindEmployees(ctx, strings.Join(args[2:], " "))
		if err != nil {
			return err
		}
		if len(found) == 0 {
			fmt.Fprintln(stdout, "No staff found. (Teachers aren't listed here: use their teacher id from HolliHop.)")
		}
		for _, e := range found {
			var offices []string
			for _, o := range e.Offices {
				offices = append(offices, o.Name)
			}
			fired := ""
			if e.Fired {
				fired = "  [fired]"
			}
			fmt.Fprintf(stdout, "employee %d  %s %s  %s  branches: %s%s\n", e.ID, e.FirstName, e.LastName, e.Position, strings.Join(offices, ", "), fired)
		}
		return nil
	}

	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	// HolliHop, when configured, checks that a granted employee exists and
	// isn't fired, and supplies their name.
	var hh admin.HolliHop
	if cfg.HolliHopBaseURL != "" && cfg.HolliHopAuthKey != "" {
		hh = hollihop.New(cfg.HolliHopBaseURL, cfg.HolliHopAuthKey)
	}
	svc := admin.NewService(pool, hh)
	offices, err := svc.Offices(ctx)
	if err != nil {
		return err
	}
	officeName := map[int32]string{}
	for _, o := range offices {
		officeName[o.ID] = o.Name
	}

	switch args[1] {
	case "offices":
		for _, o := range offices {
			fmt.Fprintf(stdout, "%d  %s\n", o.ID, o.Name)
		}
		return nil
	case "list":
		list, err := svc.List(ctx)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(stdout, "Nobody has panel access yet.")
		}
		accounts, err := svc.Accounts(ctx)
		if err != nil {
			return err
		}
		usernames := map[int32]string{}
		for _, a := range accounts {
			usernames[a.ID] = a.Username
		}
		for _, a := range list {
			scope := scopeText(admin.Role(a.Role), a.OfficeIds, officeName)
			last := "never signed in"
			if a.LastLoginAt.Valid {
				last = "last sign-in " + a.LastLoginAt.Time.Format("2006-01-02 15:04")
			}
			name := a.Name
			if u, ok := usernames[a.MemberID]; ok && a.MemberType == admin.TypeAccount {
				name += " (@" + u + ")"
			}
			fmt.Fprintf(stdout, "%s %d  %s  %s  (%s)\n", strings.ToLower(a.MemberType), a.MemberID, name, scope, last)
		}
		return nil
	case "revoke":
		id, _ := strconv.ParseInt(args[3], 10, 32)
		if err := svc.Revoke(ctx, memberType(args[2]), int32(id)); errors.Is(err, admin.ErrNotFound) {
			return fmt.Errorf("%s %d has no panel access", args[2], id)
		} else if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Panel access of %s %d removed.\n", args[2], id)
		return nil
	case "account":
		return runAccount(ctx, cfg, svc, offices, officeName, args, stdout)
	}

	// grant
	id, _ := strconv.ParseInt(args[3], 10, 32)
	role := admin.Role(args[5])
	var ids []int32
	if role.Branched() {
		if ids, err = officeIDs(offices, args[7]); err != nil {
			return err
		}
	}
	a, err := svc.Grant(ctx, memberType(args[2]), int32(id), "", role, ids)
	if err != nil {
		return fmt.Errorf("%s %d: %w", args[2], id, err)
	}
	how := "with their HolliHop login"
	if a.MemberType == admin.TypeAccount {
		how = "with their SATMAKON account"
	}
	fmt.Fprintf(stdout, "%s %d (%s) can now sign in to the admin panel %s: %s.\n", args[2], id, a.Name, how, scopeText(role, a.OfficeIds, officeName))
	return nil
}

// runAccount makes a SATMAKON account, or a new setup link for one.
func runAccount(ctx context.Context, cfg config.Config, svc *admin.Service, offices []admin.Office, officeName map[int32]string, args []string, stdout io.Writer) error {
	var link admin.SetupLink
	if args[2] == "link" {
		a, err := svc.AccountByUsername(ctx, args[3])
		if errors.Is(err, admin.ErrNotFound) {
			return fmt.Errorf("no SATMAKON account %q (see: makonbook admin list)", args[3])
		} else if err != nil {
			return err
		}
		if link, err = svc.NewSetupLink(ctx, nil, a.ID); err != nil {
			return err
		}
	} else {
		role := admin.Role(args[6])
		var ids []int32
		var err error
		if role.Branched() {
			if ids, err = officeIDs(offices, args[8]); err != nil {
				return err
			}
		}
		if link, err = svc.CreateAccount(ctx, nil, args[3], args[4], role, ids); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "account %d  %s (@%s)  %s\n", link.Account.ID, link.Account.Name, link.Account.Username, scopeText(role, ids, officeName))
	}
	base := "https://<admin host>"
	if cfg.AdminHost != "" {
		base = "https://" + cfg.AdminHost
	}
	fmt.Fprintf(stdout, "Send this link to %s; it works once, until %s:\n%s/setup#%s\n",
		link.Account.Name, link.ExpiresAt.Format("2006-01-02 15:04 MST"), base, link.Token)
	return nil
}

// officeIDs reads a list of branches, by name or id.
func officeIDs(offices []admin.Office, list string) ([]int32, error) {
	var ids []int32
	for _, want := range strings.Split(list, ",") {
		want = strings.TrimSpace(want)
		found := false
		for _, o := range offices {
			if strings.EqualFold(o.Name, want) || strconv.Itoa(int(o.ID)) == want {
				ids, found = append(ids, o.ID), true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("no branch %q (see: makonbook admin offices)", want)
		}
	}
	return ids, nil
}

// scopeText is a role with its branches: "Admin: NOVZA, MINOR".
func scopeText(role admin.Role, ids []int32, officeName map[int32]string) string {
	if !role.Branched() {
		return roleNames[role] + ", all branches"
	}
	var names []string
	for _, id := range ids {
		names = append(names, officeName[id])
	}
	return roleNames[role] + ": " + strings.Join(names, ", ")
}
