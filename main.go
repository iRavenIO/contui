package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/auth"
	"gitlab.com/koushamad/tuikit/dav"
	"gitlab.com/koushamad/tuikit/ui"
	"golang.org/x/term"
)

var version = "dev"

const usage = `contui: Apple's Contacts in the terminal, for iCloud and Google

  contui                          the contacts window
  contui login [icloud|google]    add an account (shared with caltui and mailtui)
  contui logout ACCOUNT           remove one
  contui accounts                 the accounts
  contui list [--group NAME] [--json]
  contui search TEXT [--json]     names, numbers, emails, companies, notes
  contui show NAME [--json]       one card ("Ali", part of a name, or an ID)
  contui add NAME [--phone [LABEL=]NUMBER]... [--email [LABEL=]ADDRESS]...
             [--company C] [--title T] [--birthday 1990-03-12|--03-12]
             [--note T] [--account ACCOUNT] [--json]
  contui edit NAME [--name N] [--add-phone [LABEL=]N] [--remove-phone N]
             [--add-email ...] [--remove-email ...] [--company ...] [--title ...]
             [--birthday ...] [--note ...] [--nickname ...] [--json]
  contui delete NAME [--yes]
  contui groups [--json]
  contui birthdays [--days 30] [--json]
  contui export NAME > card.vcf   the contact as a vCard
  contui sync
  contui config [KEY [VALUE]]     sort (last|first), default_account

contui help COMMAND (or COMMAND --help) explains one command.
`

func main() {
	dav.UserAgent = "contui/" + version
	cmd, args := "", []string(nil)
	if len(os.Args) > 1 {
		cmd, args = os.Args[1], os.Args[2:]
	}
	if err := dispatch(cmd, args); err != nil {
		fmt.Fprintln(os.Stderr, "contui:", err)
		os.Exit(1)
	}
}

func dispatch(cmd string, args []string) error {
	if v := os.Getenv("CONTUI_PASSWORD"); v != "" && os.Getenv("TUI_PASSWORD") == "" {
		os.Setenv("TUI_PASSWORD", v)
	}
	switch cmd {
	case "":
		return runWindow()
	case "-h", "--help", "help":
		if len(args) > 0 {
			return printCommandHelp(os.Stdout, args[0])
		}
		fmt.Print(usage)
		return nil
	case "-v", "--version", "version":
		fmt.Println("contui", version)
		return nil
	case "login":
		return loginCmd(args)
	case "logout":
		return logoutCmd(os.Stdout, strings.Join(args, " "))
	case "accounts":
		return accountsCmd(os.Stdout)
	case "config":
		return configCmd(args)
	}
	if ok, err := newApp().run(cmd, args); ok {
		return err
	}
	return fmt.Errorf("unknown command %q; see contui help", cmd)
}

func loginIO() auth.IO {
	lio := auth.IO{Tool: "contui", In: bufio.NewReader(os.Stdin), Out: os.Stdout, Keychain: true}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		lio.Open = auth.OpenURL
		if auth.CanReadClipboard() {
			lio.Clipboard = auth.ReadClipboard
		}
		lio.Secret = func(watch func() (string, bool)) (string, error) {
			pw, err := auth.ReadSecret(os.Stdin, os.Stdout, watch)
			if err == nil && pw != "" {
				fmt.Printf("   (%d characters)\n", len([]rune(auth.CleanPassword(pw))))
			}
			return pw, err
		}
	} else {
		lio.Secret = func(func() (string, bool)) (string, error) {
			line, err := lio.In.ReadString('\n')
			if line == "" {
				return "", err
			}
			return line, nil
		}
	}
	return lio
}

func loginCmd(args []string) error {
	lio := loginIO()
	kind := ""
	if len(args) > 0 {
		kind = strings.ToLower(args[0])
	}
	if kind == "" {
		fmt.Println("Which account?  1  iCloud   2  Google")
		fmt.Print("> ")
		ans, _ := lio.In.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(ans)) {
		case "1", "icloud", "i":
			kind = account.ICloud
		case "2", "google", "g":
			kind = account.Google
		default:
			return errors.New("not signed in: choose 1 (iCloud) or 2 (Google)")
		}
	}
	ctx := context.Background()
	switch kind {
	case account.ICloud:
		_, err := auth.LoginICloud(ctx, lio)
		return err
	case account.Google:
		_, err := auth.LoginGoogle(ctx, lio, auth.ScopeContacts)
		return err
	}
	return fmt.Errorf("contui signs in to icloud or google, not %q", kind)
}

func logoutCmd(out io.Writer, ref string) error {
	list, _, err := account.Load()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "Not signed in to any account.")
		return nil
	}
	var a account.Account
	if ref == "" {
		if len(list) > 1 {
			return errors.New("which account? contui logout google, contui logout icloud (contui accounts lists them)")
		}
		a = list[0]
	} else if a, err = list.Find(ref); err != nil {
		return err
	}
	if err := auth.Forget(a); err != nil {
		return err
	}
	if s, err := openStore(); err == nil {
		s.DropAccount(a.ID())
		_ = s.Save()
		s.Close()
	}
	fmt.Fprintf(out, "Signed out of %s (%s); its sign-in and its cached contacts are gone.\n", account.KindName(a.Kind), a.User)
	fmt.Fprintln(out, "The other tools (caltui, mailtui) share the sign-in, so it is gone there too.")
	return nil
}

func accountsCmd(w io.Writer) error {
	list, _, err := account.Load()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(w, "No accounts yet: contui login icloud, or contui login google.")
		return nil
	}
	s, _, _ := loadSnapshot()
	for _, a := range list {
		n := 0
		if s != nil {
			for _, b := range s.Collections {
				if b.Account == a.ID() {
					n += len(b.Objects)
				}
			}
		}
		fmt.Fprintf(w, "%-7s %s  (%d cards)\n", account.KindName(a.Kind), a.User, n)
	}
	return nil
}

func configCmd(args []string) error {
	cfg, err := loadConfig()
	if err != nil && len(args) < 2 {
		return err
	}
	switch len(args) {
	case 0:
		fmt.Println("Settings in", configPath()+":")
		sort := "last"
		if !cfg.SortByLast {
			sort = "first"
		}
		fmt.Printf("  %-16s %-20s %s\n", "sort", sort, configKeys["sort"])
		fmt.Printf("  %-16s %-20s %s\n", "default_account", cfg.DefaultAccount, configKeys["default_account"])
		return nil
	case 1:
		if _, ok := configKeys[args[0]]; !ok {
			return fmt.Errorf("unknown setting %q", args[0])
		}
	}
	if len(args) == 1 {
		return nil
	}
	return setConfigValue(args[0], strings.Join(args[1:], " "))
}

func runWindow() error {
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("the window needs a terminal; see contui help for the commands")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	mode := ui.Colors256
	switch {
	case os.Getenv("NO_COLOR") != "":
		mode = ui.ColorsOff
	case strings.Contains(os.Getenv("COLORTERM"), "truecolor") || strings.Contains(os.Getenv("COLORTERM"), "24bit"):
		mode = ui.ColorsTrue
	}
	m := newModel(cfg, time.Now, mode, lipgloss.HasDarkBackground())
	_, err = tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

func printCommandHelp(w io.Writer, name string) error {
	h, ok := commandHelp[name]
	if !ok {
		return fmt.Errorf("no command %q; see contui help", name)
	}
	fmt.Fprintln(w, h)
	return nil
}

var commandHelp = map[string]string{
	"list":      "contui list [--group NAME] [--json]\n\nEvery contact, sorted by last name (contui config sort first changes it);\nwith --group, the members of one group.",
	"search":    "contui search TEXT [--json]\n\nContacts whose name, nickname, company, title, notes or email contain TEXT,\nor whose number contains its digits (\"0612\" finds +31 6 12...).",
	"show":      "contui show NAME [--json]\n\nOne card. NAME is a whole name, a part of one, a nickname or an ID; when\ntwo contacts match, both are listed.",
	"add":       "contui add NAME [options]\n\n  --phone [LABEL=]NUMBER    again for more; LABEL mobile (default), home, work,\n                            iPhone, main, or your own\n  --email [LABEL=]ADDRESS   again for more; LABEL home (default), work, other\n  --company C, --title T, --note T\n  --birthday 1990-03-12     or --03-12 without the year\n  --first F --last L        when the name is not \"first last\"\n  --account ACCOUNT         icloud, google or an address (default: default_account)\n\n  contui add Ali Ahmadi --phone +31612345678 --email work=ali@iraven.io",
	"edit":      "contui edit NAME [options]\n\nChanges only what is given.\n\n  --name N, --first F, --last L, --nickname N\n  --add-phone [LABEL=]N, --remove-phone N (again for more)\n  --add-email [LABEL=]E, --remove-email E\n  --company C, --title T, --birthday D, --note T (\"\" clears)\n\n  contui edit Ali --add-phone work=+31 20 123 4567",
	"delete":    "contui delete NAME [--yes]\n\nDeletes a contact (it asks first; --yes does not).",
	"groups":    "contui groups [--json]\n\nThe groups (iCloud's) and how many are in each.",
	"birthdays": "contui birthdays [--days 30] [--json]\n\nThe birthdays of the coming days, soonest first, with the age when the\nyear is known.",
	"export":    "contui export NAME > card.vcf\n\nThe contact as a vCard, exactly as the server has it.",
	"sync":      "contui sync\n\nSends changes made offline and reads what changed. The other commands do\nthis by themselves when the cache is over a minute old.",
}
