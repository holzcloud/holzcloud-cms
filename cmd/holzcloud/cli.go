// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/config"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/licenses"
	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/user"
)

// usage is printed for `holzcloud help` and on an unknown subcommand.
const usage = `holzcloud — self-hosted CMS

Usage:
  holzcloud [serve]                 run the HTTP server (default)
  holzcloud version                 print version and commit
  holzcloud licenses                print the licence texts of the third-party components
  holzcloud user list               list accounts
  holzcloud user create             create an account
  holzcloud user passwd             set a password and sign the account out everywhere
  holzcloud user sso                link an account to single sign-on, or forget what it remembers
  holzcloud user 2fa status         show who has a second factor
  holzcloud user 2fa disable        remove a second factor (the way back in)
  holzcloud backup <dir>            write a verified database snapshot
  holzcloud migrate status|up       show or apply pending migrations
  holzcloud compact                 rebuild the search index and the database file (VACUUM)
  holzcloud rerender                re-render every page from its Markdown
  holzcloud thumbnails [-force]     generate the scaled copies of older images; -force rebuilds them for every image
  holzcloud check [-copy] [-files DIR]
                                    integrity check; with -files, also every media row whose file DIR lacks (exit 3);
                                    -copy: the database is a throwaway copy, migrated without a pre-upgrade snapshot
  holzcloud template check <path>   check a template directory or .zip
  holzcloud template spec           print the template authoring specification
  holzcloud ai key create           create a key for an AI assistant (-name, -level read|content|admin, -customer-data)
  holzcloud ai key list|revoke <id> show or withdraw the keys
  holzcloud export -website <id|domain> <dir>
                                    write a website as plain HTML files

Passwords are read from stdin so they never reach the shell history:
  echo -n 'new password' | holzcloud user passwd -email admin@example.com

Every subcommand honours the same HOLZCLOUD_* environment variables as the
server. See deploy/DEPLOY.md for the recovery procedure.
`

// runCLI dispatches a subcommand. It returns false when args carry no
// subcommand, in which case the caller starts the server.
func runCLI(args []string) (handled bool, err error) {
	if len(args) < 2 {
		return false, nil
	}
	switch args[1] {
	case "serve":
		return false, nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return true, nil
	case "version", "-version", "--version":
		fmt.Printf("holzcloud %s (%s)\n", Version, Commit)
		return true, nil
	case "licenses", "licences":
		return true, cmdLicenses(os.Stdout)
	case "user":
		return true, cmdUser(args[2:])
	case "backup":
		return true, cmdBackup(args[2:])
	case "migrate":
		return true, cmdMigrate(args[2:])
	case "compact":
		return true, cmdCompact(args[2:])
	case "rerender":
		return true, cmdRerender(args[2:])
	case "thumbnails":
		return true, cmdThumbnails(args[2:])
	case "check":
		return true, cmdCheck(args[2:])
	case "template":
		return true, cmdTemplate(args[2:])
	case "ai":
		return true, cmdAI(args[2:])
	case "export":
		return true, cmdExport(args[2:])
	default:
		if strings.HasPrefix(args[1], "-") {
			// A bare flag is meant for the server, not a subcommand.
			return false, nil
		}
		fmt.Fprint(os.Stderr, usage)
		return true, fmt.Errorf("unknown command %q", args[1])
	}
}

// cmdLicenses prints the third-party notices the binary carries, unchanged.
// They are a verbatim legal document: not translated, not reflowed.
func cmdLicenses(w io.Writer) error {
	_, err := io.WriteString(w, licenses.Text())
	return err
}

// openForCLI loads the configuration and opens the database with migrations
// applied, which is what every subcommand needs and nothing more — no HTTP
// server, no session manager. Before it migrates it writes the same
// pre-upgrade snapshot the service writes, so a new binary that first meets
// the database through a subcommand leaves the way back that a refusal of a
// newer schema names.
func openForCLI() (config.Config, *db.DB, error) {
	return openForCLISnapshot(true)
}

// openForCLISnapshot is openForCLI, with the pre-upgrade snapshot left out when
// snapshotFirst is false: for `check -copy`, which migrates a throwaway copy
// that needs no way back.
func openForCLISnapshot(snapshotFirst bool) (config.Config, *db.DB, error) {
	cfg, err := config.Load()
	if err != nil {
		return cfg, nil, err
	}
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		return cfg, nil, fmt.Errorf("open database at %s: %w", cfg.DBPath, err)
	}
	// Every subcommand that opens the database refuses here, backup included,
	// so an older backup script with this binary fails loudly rather than
	// snapshotting a schema it does not know. The error is returned unwrapped:
	// the operator reads "error: the database is at migration level …".
	if err := db.RefuseNewerSchema(context.Background(), database.Write); err != nil {
		database.Close()
		return cfg, nil, err
	}
	snapshot := ""
	if snapshotFirst {
		snapshot, err = snapshotBeforeMigrating(cfg, database)
		if err != nil {
			database.Close()
			return cfg, nil, fmt.Errorf("pre-upgrade snapshot: %w", err)
		}
	}
	if err := db.RunMigrations(database.Write); err != nil {
		database.Close()
		if snapshot != "" {
			// Quoted like the service's "restore with:" line: the
			// operator copies this path into a shell.
			return cfg, nil, fmt.Errorf("migrations: %w (the database before them is in %s)", err, shellWord(snapshot))
		}
		return cfg, nil, fmt.Errorf("migrations: %w", err)
	}
	// The marker of an unfinished migration belongs to the data directory's
	// own database; check -copy migrates a throwaway copy and leaves it alone.
	if snapshotFirst {
		forgetPreUpgradeSnapshot(cfg)
	}
	return cfg, database, nil
}

func argon2ParamsFor(cfg config.Config) auth.Argon2Params {
	return auth.Argon2Params{
		Memory:      cfg.Argon2Memory,
		Iterations:  cfg.Argon2Iterations,
		Parallelism: cfg.Argon2Parallelism,
		SaltLength:  16,
		KeyLength:   32,
	}
}

// readPassword takes the password from stdin, so it never appears in the shell
// history or in the process list.
func readPassword(in io.Reader) (string, error) {
	data, err := io.ReadAll(bufio.NewReader(in))
	if err != nil {
		return "", fmt.Errorf("read password from stdin: %w", err)
	}
	pw := strings.TrimRight(string(data), "\r\n")
	if pw == "" {
		return "", errors.New("no password on stdin — pipe it in, e.g. echo -n 'secret' | holzcloud user passwd -email ...")
	}
	return pw, nil
}

func cmdUser(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: holzcloud user list|create|passwd|2fa|sso")
	}

	cfg, database, err := openForCLI()
	if err != nil {
		return err
	}
	defer database.Close()

	store := user.NewStore(database, argon2ParamsFor(cfg))
	ctx := context.Background()

	switch args[0] {
	case "2fa":
		return cmdUserTwoFactor(ctx, store, args[1:], cfg.SSOEnabled)
	case "sso":
		return cmdUserSSO(ctx, store, args[1:], os.Stdout)
	case "list":
		users, err := store.List(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tROLE\tEMAIL\tNAME\tCREATED")
		for _, u := range users {
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\n", u.ID, u.Role, u.Email, u.Name, u.CreatedAt)
		}
		return w.Flush()

	case "create":
		fs := flag.NewFlagSet("user create", flag.ContinueOnError)
		email := fs.String("email", "", "email address")
		name := fs.String("name", "", "display name")
		role := fs.String("role", user.RoleAdmin, "admin or editor")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *email == "" {
			return errors.New("-email is required")
		}
		pw, err := readPassword(os.Stdin)
		if err != nil {
			return err
		}
		id, err := store.Create(ctx, *name, *email, pw, *role)
		if err != nil {
			return err
		}
		fmt.Printf("created user %d (%s, %s)\n", id, *email, *role)
		return nil

	case "passwd":
		return cmdUserPasswd(ctx, os.Stdin, os.Stdout, cfg, database, store, args[1:])

	default:
		return fmt.Errorf("unknown user command %q", args[0])
	}
}

// cmdUserSSO is `holzcloud user sso`: the link between an account and an
// identity at the identity provider, and what OpenID Connect remembered of it.
//
// It is the one way an account made by hand becomes reachable through single
// sign-on. A sign-in never links an account by its address — whoever was
// quicker on the day it was switched on would decide the link — so an operator
// does it here, on purpose, naming both sides.
//
// -reset-subject forgets the remembered issuer and sub, of one account or with
// -all of every account, and keeps the links: what an operator runs after the
// provider has changed how it makes subs.
func cmdUserSSO(ctx context.Context, store *user.Store, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("user sso", flag.ContinueOnError)
	email := fs.String("email", "", "email address of the account")
	username := fs.String("username", "", "the identity's username at the identity provider (X-authentik-username)")
	unlink := fs.Bool("unlink", false, "remove the link instead of setting it")
	reset := fs.Bool("reset-subject", false, "forget the identity remembered from the OpenID Connect sign-in; the link stays")
	all := fs.Bool("all", false, "with -reset-subject: every account")
	if err := fs.Parse(args); err != nil {
		return err
	}
	name := strings.TrimSpace(*username)
	switch {
	case *all && !*reset:
		return errors.New("-all goes with -reset-subject only")
	case *all && *email != "":
		return errors.New("-all and -email exclude each other")
	case *reset && (*username != "" || *unlink):
		return errors.New("-reset-subject goes without -username and -unlink")
	}
	const next = "The next OpenID Connect sign-in with the linked username is remembered."

	if *all {
		n, err := store.ResetAllSSOSubjects(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "forgot the remembered identity of %d account(s). %s\n", n, next)
		return nil
	}

	if *email == "" {
		return errors.New("-email is required")
	}
	if !*reset && !*unlink && name == "" {
		return errors.New("-username is required (or -unlink, or -reset-subject)")
	}
	u, err := store.GetByEmail(ctx, *email)
	if err != nil {
		return err
	}
	if u == nil {
		return fmt.Errorf("no account with email %q", *email)
	}

	if *reset {
		had, err := store.ResetSSOSubject(ctx, u.ID)
		if err != nil {
			return err
		}
		if !had {
			fmt.Fprintf(out, "user %d (%s) had no remembered identity. %s\n", u.ID, u.Email, next)
			return nil
		}
		fmt.Fprintf(out, "forgot the remembered identity of user %d (%s). %s\n", u.ID, u.Email, next)
		return nil
	}

	if *unlink {
		name = ""
	}
	if err := store.LinkSSO(ctx, u.ID, name); err != nil {
		if errors.Is(err, user.ErrSSOUsernameTaken) {
			return fmt.Errorf("the identity %q is already linked to another account", name)
		}
		return err
	}
	if name == "" {
		fmt.Fprintf(out, "unlinked user %d (%s); it can no longer sign in through single sign-on\n", u.ID, u.Email)
		return nil
	}
	fmt.Fprintf(out, "linked user %d (%s) to the identity %q. %s\n", u.ID, u.Email, name, next)
	return nil
}

// cmdUserPasswd is `holzcloud user passwd`: the password comes from in, the
// report goes to w.
//
// It also ends every session of the account. A password is set from the shell
// when somebody is locked out or an account may be in other hands, and the
// running server reads sessions from the database on every request, so this
// takes effect at once and needs no restart.
func cmdUserPasswd(ctx context.Context, in io.Reader, w io.Writer, cfg config.Config,
	database *db.DB, store *user.Store, args []string) error {
	fs := flag.NewFlagSet("user passwd", flag.ContinueOnError)
	email := fs.String("email", "", "email address of the account")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email == "" {
		return errors.New("-email is required")
	}
	u, err := store.GetByEmail(ctx, *email)
	if err != nil {
		return err
	}
	if u == nil {
		return fmt.Errorf("no account with email %q", *email)
	}
	pw, err := readPassword(in)
	if err != nil {
		return err
	}
	if err := store.SetPassword(ctx, u.ID, pw); err != nil {
		return err
	}
	fmt.Fprintf(w, "password updated for %s (id %d)\n", u.Email, u.ID)

	sm := auth.NewSessionManager(auth.NewSQLiteStore(database.Write), cfg.Secure)
	if err := auth.DestroyUserSessions(ctx, sm, u.ID, ""); err != nil {
		return fmt.Errorf("the password was changed, but the sessions of the account could not be ended: %w", err)
	}
	fmt.Fprintln(w, "every open session of this account has been ended")
	return nil
}

func cmdBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: holzcloud backup <target-file-or-directory>")
	}

	_, database, err := openForCLI()
	if err != nil {
		return err
	}
	defer database.Close()

	target, err := db.Backup(context.Background(), database, fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Printf("backup written and verified: %s\n", target)
	return nil
}

func cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	files := fs.String("files", "",
		"also list every media row whose file `DIR` (a data directory or a backup of one) lacks")
	onCopy := fs.Bool("copy", false,
		"the database is a throwaway copy: migrate it without writing a pre-upgrade snapshot")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("usage: holzcloud check [-copy] [-files DIR]")
	}
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "files" })
	if given && *files == "" {
		return errors.New("check -files: needs a directory")
	}
	return runCheck(os.Stdout, *files, *onCopy)
}

// runCheck is `holzcloud check`, writing its report to w. With files set it
// also checks that every media row's file is below that directory.
//
// With onCopy set (`-copy`) the database is a throwaway copy, which restore.sh
// makes of the backup in a temporary directory: an older one is migrated
// without the pre-upgrade snapshot every other subcommand writes first. That
// snapshot would be a second full copy of the database in the same temporary
// directory, on a /tmp that may be a small tmpfs, and a way back for a copy
// that is deleted a moment later. A binary older than 0.1.5 ignores its
// arguments, so the flag costs restore.sh nothing with one.
//
// The lines are a contract with deploy/restore.sh, which runs this on the
// copy of a backup it is about to restore:
//
//	integrity: <result>
//	files: <N> rows checked, <M> missing
//	MISSING media/<website_id>/<filename> (media row <id>, website <website_id>, original name <quoted>)
//	MISSING media/<website_id>/<filename> (media_variants row <id>, label <quoted>, of media row <media_id>)
//	MISSING in media/<website_id>: file name <quoted> (media row <id>, website <website_id>, original name <quoted>)
//	MISSING (media row <id>, website <website_id>): file name <quoted> is not a plain file name
//
// Originals come before variants. A name that names one file but holds a
// character that is not printed raw (an NBSP or a zero-width space kept from
// an upload's extension, a control character, a bidi override) is looked up
// like any other — a file that is there is not missing — and, when absent,
// gets the third shape. A name that does not name one file inside the website
// directory ("..", a "/") is never followed and gets the fourth. Both take the
// variant's own parenthesis for a variant. When a variant is among the missing, a closing line names
// `holzcloud thumbnails`, which rebuilds it from its original.
//
// The "files:" line is printed whenever the files were checked, nothing
// missing included, because an older binary ignores -files and restore.sh has
// to tell "nothing missing" from "not looked". Every string that comes from the
// database is printed quoted, with one exception: the file name inside the path
// of a MISSING line, which is printed as it is, and only after media's
// plainName has found it to be printable characters without a separator (no
// control character, no bidi override, no invisible space). So none can start a
// line of its own or show the operator another name than the stored one. A missing
// file ends with status 3 and an empty message: the report is already out, and
// 3 is not 1, a check that failed.
func runCheck(w io.Writer, files string, onCopy bool) error {
	if files != "" {
		if info, err := os.Stat(files); err != nil || !info.IsDir() {
			return fmt.Errorf("check -files: %s is not a directory", files)
		}
	}

	_, database, err := openForCLISnapshot(!onCopy)
	if err != nil {
		return err
	}
	defer database.Close()

	ctx := context.Background()
	result, err := db.QuickCheck(ctx, database.Read)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "integrity: %s\n", result)
	if result != "ok" {
		return errors.New("database reports corruption — restore from a backup")
	}
	if files == "" {
		return nil
	}

	checked, missing, err := media.NewStore(database).MissingFiles(ctx, files)
	if err != nil {
		return fmt.Errorf("check -files: %w", err)
	}
	fmt.Fprintf(w, "files: %d rows checked, %d missing\n", checked, len(missing))
	variantMissing := false
	for _, m := range missing {
		row := fmt.Sprintf("media row %d, website %d", m.RowID, m.WebsiteID)
		if m.Table == "media_variants" {
			variantMissing = true
			row = fmt.Sprintf("media_variants row %d, label %q, of media row %d", m.RowID, m.Label, m.MediaID)
		}
		switch {
		case m.Unsafe:
			fmt.Fprintf(w, "MISSING (%s): file name %q is not a plain file name\n", row, m.Filename)
		case m.Quoted && m.Table == "media_variants":
			fmt.Fprintf(w, "MISSING in %s: file name %q (%s)\n", websiteDirRel(m.WebsiteID), m.Filename, row)
		case m.Quoted:
			fmt.Fprintf(w, "MISSING in %s: file name %q (%s, original name %q)\n",
				websiteDirRel(m.WebsiteID), m.Filename, row, m.OriginalName)
		case m.Table == "media_variants":
			fmt.Fprintf(w, "MISSING %s (%s)\n", m.Rel, row)
		default:
			fmt.Fprintf(w, "MISSING %s (%s, original name %q)\n", m.Rel, row, m.OriginalName)
		}
	}
	if variantMissing {
		fmt.Fprintln(w, "a missing variant can be rebuilt with: holzcloud thumbnails")
	}
	if len(missing) > 0 {
		return &exitError{code: 3}
	}
	return nil
}

// websiteDirRel is a website's media directory below a data directory, with
// forward slashes, taken from media.Path so the layout is spelled once.
func websiteDirRel(websiteID int64) string {
	return filepath.ToSlash(filepath.Dir(media.Path("", websiteID, "f")))
}

func cmdCompact(args []string) error {
	_, database, err := openForCLI()
	if err != nil {
		return err
	}
	defer database.Close()

	before, after, err := db.Compact(context.Background(), database)
	if err != nil {
		return err
	}
	fmt.Printf("compacted: %d -> %d bytes (%d reclaimed)\n", before, after, before-after)
	return nil
}

func cmdMigrate(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: holzcloud migrate status|up")
	}

	_, database, err := openForCLI()
	if err != nil {
		return err
	}
	defer database.Close()

	switch args[0] {
	case "status":
		// openForCLI already applied everything, so reaching here means current.
		version, err := db.CurrentVersion(database.Write)
		if err != nil {
			return err
		}
		fmt.Printf("schema version: %d (up to date)\n", version)
		return nil
	case "up":
		version, err := db.CurrentVersion(database.Write)
		if err != nil {
			return err
		}
		fmt.Printf("migrations applied, schema version: %d\n", version)
		return nil
	default:
		return fmt.Errorf("unknown migrate command %q", args[0])
	}
}

// cmdRerender re-renders every page from its stored Markdown.
//
// Needed whenever the rendering pipeline changes: enabling raw HTML in goldmark
// only affects pages saved afterwards, so without this an existing page keeps
// the empty body the old renderer produced.
func cmdRerender(args []string) error {
	fs := flag.NewFlagSet("rerender", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "report what would change without writing")
	if err := fs.Parse(args); err != nil {
		return err
	}

	_, database, err := openForCLI()
	if err != nil {
		return err
	}
	defer database.Close()

	ctx := context.Background()
	rows, err := database.Read.QueryContext(ctx,
		`SELECT id, website_id, slug, content_markdown, content_html FROM pages ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list pages: %w", err)
	}

	type change struct {
		id        int64
		websiteID int64
		slug      string
		html      string
	}
	var changes []change
	var total int

	for rows.Next() {
		var id, websiteID int64
		var slug, markdown, storedHTML string
		if err := rows.Scan(&id, &websiteID, &slug, &markdown, &storedHTML); err != nil {
			rows.Close()
			return fmt.Errorf("scan page: %w", err)
		}
		total++
		rendered, err := page.RenderMarkdown(markdown)
		if err != nil {
			rows.Close()
			return fmt.Errorf("render page %d: %w", id, err)
		}
		if rendered != storedHTML {
			changes = append(changes, change{id, websiteID, slug, rendered})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	fmt.Printf("%d pages, %d would change\n", total, len(changes))
	for _, c := range changes {
		fmt.Printf("  site %d  /%s (id %d)\n", c.websiteID, c.slug, c.id)
	}
	if *dryRun || len(changes) == 0 {
		return nil
	}

	tx, err := database.Write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()
	for _, c := range changes {
		if _, err := tx.ExecContext(ctx,
			`UPDATE pages SET content_html = $1, search_text = $2, search_rev = $3 WHERE id = $4`,
			c.html, page.VisibleText(c.html), page.SearchRev, c.id); err != nil {
			return fmt.Errorf("update page %d: %w", c.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	fmt.Printf("re-rendered %d pages\n", len(changes))
	return nil
}

// cmdUserTwoFactor is the way back in when a phone is gone.
//
// Two-factor is compulsory for administrators, which makes the phone a single
// point of failure for the whole installation unless there is a door that does
// not go through it. Recovery codes are the first answer; this is the second,
// for when those have run out too.
//
// It deliberately requires shell access to the machine — the one thing an
// attacker who has the password but not the phone does not have.
func cmdUserTwoFactor(ctx context.Context, store *user.Store, args []string, ssoEnabled bool) error {
	if len(args) == 0 {
		return errors.New("usage: holzcloud user 2fa status|disable -email <address>")
	}

	fs := flag.NewFlagSet("2fa", flag.ContinueOnError)
	email := fs.String("email", "", "account address")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	switch args[0] {
	case "status":
		users, err := store.List(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tROLE\tEMAIL\tSECOND FACTOR\tRECOVERY CODES LEFT")
		for _, u := range users {
			if *email != "" && !strings.EqualFold(u.Email, *email) {
				continue
			}
			tf, err := store.GetTwoFactor(ctx, u.ID)
			if err != nil {
				return err
			}
			state, left := "off", 0
			if tf != nil && tf.Enabled() {
				state, left = "on", tf.RecoveryLeft
			}
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%d\n", u.ID, u.Role, u.Email, state, left)
		}
		return w.Flush()

	case "disable":
		if *email == "" {
			return errors.New("usage: holzcloud user 2fa disable -email <address>")
		}
		u, err := store.GetByEmail(ctx, *email)
		if err != nil {
			return err
		}
		if u == nil {
			return fmt.Errorf("no account with address %q", *email)
		}
		if err := store.DisableTwoFactor(ctx, u.ID); err != nil {
			return err
		}
		// Saying what happens next matters: the account can sign in with its
		// password alone right now, and what the next sign-in insists on is the
		// second-factor rule's to say, not this command's.
		for _, line := range twoFactorDisabledNotice(u.Email, u.Role, ssoEnabled) {
			fmt.Println(line)
		}
		return nil
	}
	return fmt.Errorf("unknown 2fa command %q", args[0])
}

// cmdThumbnails generates the scaled copies of images uploaded before the
// pipeline existed.
//
// Without it, an upgrade leaves every existing photo full-size forever: the
// variants are made once, at upload, and nothing else ever revisits a file.
//
// With -force it rebuilds the copies of every image, which is also how an
// install replaces copies made in an older format: an opaque PNG or WebP got
// PNG copies before 0.0.6 and gets JPEG ones now. Each image's stored set is
// replaced as a whole and the files the old set named are deleted, so no row is
// left pointing at a missing file and no old copy stays on the disk. An image
// that fails keeps its old set, which is still valid.
func cmdThumbnails(args []string) error {
	fs := flag.NewFlagSet("thumbnails", flag.ContinueOnError)
	force := fs.Bool("force", false,
		"also regenerate images that already have copies, replacing copies made in an older format")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, database, err := openForCLI()
	if err != nil {
		return err
	}
	defer database.Close()

	ctx := context.Background()
	where := `WHERE width = 0`
	if *force {
		where = ""
	}
	rows, err := database.Read.QueryContext(ctx,
		`SELECT id, website_id, filename, mime_type FROM media `+where+` ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list media: %w", err)
	}

	type item struct {
		id        int64
		websiteID int64
		filename  string
		mimeType  string
	}
	var todo []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.websiteID, &it.filename, &it.mimeType); err != nil {
			rows.Close()
			return fmt.Errorf("scan media: %w", err)
		}
		if media.CanMakeVariants(it.mimeType) {
			todo = append(todo, it)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	store := media.NewStore(database)
	var done, failed int
	for _, it := range todo {
		dir := filepath.Join(cfg.DataDir, "media", strconv.FormatInt(it.websiteID, 10))
		source := filepath.Join(dir, it.filename)

		variants, err := media.MakeVariants(source, dir, it.filename, it.mimeType, cfg.MaxMegapixels)
		if err != nil {
			// One unreadable or oversized file must not stop the run: the point
			// is to get through the whole library.
			fmt.Fprintf(os.Stderr, "  %s: %v\n", it.filename, err)
			failed++
			continue
		}
		width, height, err := media.Dimensions(source)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  %s: %v\n", it.filename, err)
			failed++
			continue
		}
		if err := store.SaveVariants(ctx, dir, it.id, width, height, variants); err != nil {
			return fmt.Errorf("save variants for %s: %w", it.filename, err)
		}
		done++
	}

	fmt.Printf("%d images processed, %d failed\n", done, failed)
	return nil
}

// parseID is a small helper for subcommands taking a numeric argument.
func parseID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%q is not a valid id", s)
	}
	return id, nil
}

// twoFactorDisabledNotice is what `holzcloud user 2fa disable` tells the
// operator afterwards.
//
// It asks auth.MustHaveSecondFactor instead of restating the rule. Until an audit
// caught it, it told every administrator "it will be asked to set up a new
// authenticator immediately", and since single sign-on arrived that is false for somebody who
// signs in through the identity provider: exactly the family of defect that is
// right at every known place and silently wrong at one overlooked place, here
// the sixth statement of a rule whose five call sites had all been changed.
func twoFactorDisabledNotice(email, role string, ssoEnabled bool) []string {
	lines := []string{
		fmt.Sprintf("Second factor removed for %s.", email),
		"The account can now sign in with its password alone.",
	}
	if auth.MustHaveSecondFactor(role, false) {
		lines = append(lines, "Signing in with a password, it will be asked to set up a new authenticator immediately.")
		if ssoEnabled {
			lines = append(lines, "Signing in through the identity provider, it is not asked here: whether that sign-in needs a second factor is decided at the identity provider.")
		}
	}
	return lines
}
