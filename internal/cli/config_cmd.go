package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/lunalully/anon-/internal/config"
)

func (a *App) newConfigCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show or manage configuration (~/.config/anon/config.yaml)",
		Long:  "Without a subcommand, `anon config` shows the effective configuration with secrets masked.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runConfigShow()
		},
	}

	show := &cobra.Command{
		Use:   "show",
		Short: "Show effective configuration (secrets masked)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runConfigShow()
		},
	}

	var force bool
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Create a complete default configuration file (mode 0600)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := a.effectiveConfigPath()
			if err := config.InitFile(path, force); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "created %s\n", path)
			fmt.Fprintln(a.out, "edit it directly or use: anon config set <key> <value>")
			if a.engine != nil {
				return a.reload()
			}
			return nil
		},
	}
	initCmd.Flags().BoolVar(&force, "force", false, "overwrite an existing configuration file")

	pathCmd := &cobra.Command{
		Use:   "path",
		Short: "Print the configuration file path",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintln(a.out, a.effectiveConfigPath())
			return nil
		},
	}

	getCmd := &cobra.Command{
		Use:   "get <dotted.key>",
		Short: "Print one effective configuration value (secrets masked)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := a.loadConfigLight()
			if err != nil {
				return err
			}
			val, ok := config.GetValue(cfg, strings.TrimSpace(args[0]))
			if !ok {
				return fmt.Errorf("unknown or non-scalar configuration key %q", args[0])
			}
			fmt.Fprintln(a.out, val)
			return nil
		},
	}

	setCmd := &cobra.Command{
		Use:   "set <dotted.key> <value>",
		Short: "Set one configuration value (validated before writing)",
		Long:  "Updates a single dotted YAML key, validates the resulting configuration and\nwrites the file atomically with mode 0600. String values that YAML would parse\nas another type (for example a numeric token) should be quoted.",
		Example: `  anon config set workers 12
  anon config set timeout 30s
  anon config set language pt-BR
  anon config set modules.web.brave true
  anon config set api_keys.brave '"your-key-here"'`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := a.effectiveConfigPath()
			if err := config.SetKey(path, args[0], args[1]); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "updated %s in %s\n", args[0], path)
			if a.engine != nil {
				if err := a.reload(); err != nil {
					return fmt.Errorf("configuration written but runtime reload failed: %w", err)
				}
			}
			return nil
		},
	}

	cmd.AddCommand(show, initCmd, pathCmd, getCmd, setCmd)
	return cmd
}

func (a *App) runConfigShow() error {
	path := a.effectiveConfigPath()
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	status := "missing; showing defaults + environment overrides"
	if _, statErr := os.Stat(path); statErr == nil {
		status = "loaded"
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	body, err := yaml.Marshal(config.Masked(cfg))
	if err != nil {
		return err
	}
	fmt.Fprintf(a.out, "# config: %s (%s)\n", path, status)
	fmt.Fprintln(a.out, "# secrets are masked; environment overrides are reflected")
	fmt.Fprintln(a.out, "# create or refresh the file with: anon config init [--force]")
	_, err = a.out.Write(body)
	return err
}
