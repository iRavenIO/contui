# contui

Apple Contacts in the terminal, for iCloud and Google. Groups, names and the card in three columns, a filter as you type that finds numbers in any form, and a form to add and edit with labels.

It looks and works like Apple's own app, and adds vim's keys: `j` `k`, `gg`
`G`, `h` `l` between columns, `/` to search, `?` for every key, and a `:`
command line with a menu that completes as you type.

## Usage

```
contui: Apple's Contacts in the terminal, for iCloud and Google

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
```

Every command takes `--json` where it reads, for scripts and assistants.

## Signing in

One sign-in serves every tool of the family (caltui, contui, mailtui): the
accounts are listed in `~/.config/tui/accounts`, the secrets are kept in the
system keychain under "tui".

- **iCloud**: an app-specific password. `contui login icloud` opens Apple's page
  in the browser, says what to click, and takes the new password from the
  clipboard.
- **Google**: `contui login google` opens Google's sign-in in the browser and
  comes back by itself; no client ID to make.

## Build from source

```
git clone https://gitlab.com/koushamad/contui.git
cd contui
CGO_ENABLED=0 go build -o contui .
```

Google sign-in needs an OAuth client. Release builds carry one; a build of
your own reads `TUI_GOOGLE_CLIENT_ID` and `TUI_GOOGLE_CLIENT_SECRET` from the
environment. iCloud works without it.

## License

MIT
