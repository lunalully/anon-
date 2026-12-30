package cli

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lunalully/anon-/internal/engine"
	"github.com/lunalully/anon-/pkg/models"
)

func (a *App) newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "anon",
		Short: "ANON — Public-source Digital Identity Intelligence framework",
		Long: `ANON is a modular OSINT CLI for public digital-identity investigation.

It collects public evidence by username, person name and email, correlates the
results with a transparent factor model and exports HTML, JSON, TXT and CSV
reports. Run "anon" without a command for the interactive console.

ANON only queries public sources and permitted APIs. It does not authenticate
into services, enumerate accounts, access credentials, bypass CAPTCHAs or evade
rate limits. Correlations are evidence-weighted possibilities, never proof of
identity.`,
		Version:       a.version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runInteractive()
		},
	}
	root.SetVersionTemplate("anon version {{.Version}}\n")
	root.PersistentFlags().StringVar(&a.configPath, "config", a.configPath, "config file (default ~/.config/anon/config.yaml or $ANON_CONFIG)")
	root.PersistentFlags().BoolVar(&a.noColor, "no-color", a.noColor, "disable ANSI colors")

	root.AddCommand(
		a.newUserCommand(),
		a.newPersonCommand(),
		a.newDeepCommand(),
		a.newEmailCommand(),
		a.newSocialCommand(),
		a.newGitHubCommand(),
		a.newAnalyzeCommand(),
		a.newReportCommand(),
		a.newConfigCommand(),
		a.newModulesCommand(),
		a.newUpdateCommand(),
		a.newVersionCommand(),
	)
	return root
}

func (a *App) newUserCommand() *cobra.Command {
	var deep, jsonOut bool
	var sites, also []string
	cmd := &cobra.Command{
		Use:   "user <username>",
		Short: "Investigate a username across public platforms",
		Long:  "Checks public profile rules for a username and verifies native profiles via\nGitHub, Hacker News, GitLab and Keybase APIs. Shared usernames are not treated\nas proof of identity.",
		Example: `  anon user luna
  anon user luna --deep
  anon user luna --site github
  anon user luna --site github,reddit
  anon user luna --also luna_dev,lunax
  anon user luna --deep --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runInvestigation(engine.Request{
				Kind:  engine.KindUser,
				Query: args[0],
				Options: models.RunOptions{
					Deep:  deep,
					Sites: sites,
					Also:  also,
				},
			}, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&deep, "deep", false, "deep search: all compatible manifest sites, generated variations, web mentions and GitHub public activity")
	cmd.Flags().StringArrayVar(&sites, "site", nil, "limit to specific site(s): manifest name or github, gitlab, hackernews, keybase (repeatable or comma-separated)")
	cmd.Flags().StringArrayVar(&also, "also", nil, "additional operator-supplied usernames (comma-separated or repeatable)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the portable investigation JSON to stdout (progress suppressed)")
	return cmd
}

func (a *App) newPersonCommand() *cobra.Command {
	var deep, jsonOut bool
	cmd := &cobra.Command{
		Use:   "person <name>",
		Short: "Investigate a person name across public sources",
		Long:  "Searches Wikipedia, Wikidata, GitHub user search and configured web providers\nfor a name or name variant. Results are candidate mentions, not confirmed identities.",
		Example: `  anon person "Luna Example"
  anon person "Luna Example" --deep
  anon person "Luna Example" --json`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runInvestigation(engine.Request{
				Kind:    engine.KindPerson,
				Query:   strings.Join(args, " "),
				Options: models.RunOptions{Deep: deep},
			}, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&deep, "deep", false, "deep search: name variations, derived handle candidates on curated sites, and additional web queries")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the portable investigation JSON to stdout")
	return cmd
}

func (a *App) newEmailCommand() *cobra.Command {
	var deep, jsonOut bool
	cmd := &cobra.Command{
		Use:   "email <address>",
		Short: "Investigate public references associated with an email address",
		Long:  "Checks DNS mail policy (MX/SPF/DMARC), Gravatar public profiles, documented\nbreach exposure via Have I Been Pwned (optional API key), public GitHub commit\nmetadata and configured web search providers. No account enumeration, password\nrecovery probing, authentication or credential access is performed.",
		Example: `  anon email user@example.com
  anon email user@example.com --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runInvestigation(engine.Request{
				Kind:    engine.KindEmail,
				Query:   args[0],
				Options: models.RunOptions{Deep: deep},
			}, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&deep, "deep", false, "deep email investigation (same non-invasive sources; enables deep web query context)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the portable investigation JSON to stdout")
	return cmd
}

func (a *App) newSocialCommand() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "social <username>",
		Short: "Look up API-verified social profiles for a username",
		Long:  "Queries Hacker News, GitLab and Keybase public APIs for an exact username.\nNo authentication or scraping is used.",
		Example: `  anon social luna
  anon social luna --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runInvestigation(engine.Request{Kind: engine.KindSocial, Query: args[0]}, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the portable investigation JSON to stdout")
	return cmd
}

func (a *App) newGitHubCommand() *cobra.Command {
	var deep, jsonOut bool
	cmd := &cobra.Command{
		Use:   "github <username>",
		Short: "Investigate a public GitHub account via the official API",
		Long:  "Collects the public profile, owned repositories and organizations; --deep also\ncollects recent public events. Configure api_keys.github or GITHUB_TOKEN for\nhigher rate limits.",
		Example: `  anon github torvalds
  anon github torvalds --deep
  anon github torvalds --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runInvestigation(engine.Request{
				Kind:    engine.KindGitHub,
				Query:   args[0],
				Options: models.RunOptions{Deep: deep},
			}, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&deep, "deep", false, "also collect recent public events")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the portable investigation JSON to stdout")
	return cmd
}

func (a *App) newDeepCommand() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "deep <target>",
		Short: "Run a deep investigation with automatic target-type detection",
		Long:  "Automatically detects an email address, a person name (contains a space) or a\nusername, then runs the corresponding deep plan. Examples: anon deep luna,\nanon deep \"Luna Example\", anon deep user@example.com.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runInvestigation(engine.Request{
				Kind:  "deep",
				Query: strings.Join(args, " "),
			}, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the portable investigation JSON to stdout")
	return cmd
}

func (a *App) newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print ANON version and build runtime",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(a.out, "anon %s (%s/%s, %s)\n", a.version, runtime.GOOS, runtime.GOARCH, runtime.Version())
			return nil
		},
	}
}
