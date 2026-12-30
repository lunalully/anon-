package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/pkg/helpers"
)

func (a *App) newModulesCommand() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "modules",
		Short: "List, enable or disable modules",
		Long:  "Lists loaded modules with their status. Use `anon modules enable <id>` or `anon modules disable <id>` to persist a toggle in config.yaml. The correlation analyzer is mandatory and cannot be disabled.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runModulesList(jsonOut)
		},
	}
	cmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "emit module metadata as JSON")

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List modules and their status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runModulesList(jsonOut)
		},
	}
	enableCmd := &cobra.Command{
		Use:   "enable <module-id>",
		Short: "Enable a module in config.yaml",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.setModuleEnabled(args[0], true)
		},
	}
	disableCmd := &cobra.Command{
		Use:   "disable <module-id>",
		Short: "Disable a module in config.yaml",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.setModuleEnabled(args[0], false)
		},
	}
	cmd.AddCommand(listCmd, enableCmd, disableCmd)
	return cmd
}

func (a *App) runModulesList(jsonOut bool) error {
	if err := a.ensureInit(); err != nil {
		return err
	}
	infos := a.registry.Infos()
	if jsonOut {
		return writeJSON(a.out, map[string]any{"modules": infos, "count": len(infos)})
	}
	ui := a.ui
	enabled := 0
	for _, m := range infos {
		if m.Enabled {
			enabled++
		}
	}
	ui.CompactHeader("MODULE MANAGER", fmt.Sprintf("%d loaded · %d enabled · %d disabled", len(infos), enabled, len(infos)-enabled))
	rows := make([][]string, 0, len(infos))
	for _, m := range infos {
		status := "ENABLED"
		if !m.Enabled {
			status = "DISABLED"
		}
		rows = append(rows, []string{m.ID, status, ui.T("v", "v") + m.Version, m.Name, helpers.Truncate(m.Description, 120)})
	}
	ui.Table([]string{ui.T("ID", "ID"), ui.T("STATUS", "ESTADO"), ui.T("VER", "VER"), ui.T("NAME", "NOME"), ui.T("DESCRIPTION", "DESCRIÇÃO")}, rows)
	ui.Blank()
	ui.Info(ui.T("Manage", "Gerenciar"), "%s", ui.T("anon modules enable <id>  ·  anon modules disable <id>  ·  anon modules --json", "anon modules enable <id>  ·  anon modules disable <id>  ·  anon modules --json"))
	return nil
}

// setModuleEnabled persists a module toggle and reloads the runtime so the
// change is effective immediately (interactive console) or for the next run.
func (a *App) setModuleEnabled(id string, enable bool) error {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return errors.New("module id is empty")
	}
	if err := a.ensureInit(); err != nil {
		return err
	}
	info, ok := a.registry.Info(id)
	if !ok {
		return fmt.Errorf("unknown module %q (valid: username, person, email, social, github, web, correlation)", id)
	}
	if id == "correlation" && !enable {
		return errors.New("correlation is the core analyzer and cannot be disabled")
	}
	if info.Enabled == enable {
		state := "disabled"
		if enable {
			state = "enabled"
		}
		a.ui.Info(a.ui.T("Module", "Módulo"), "%s is already %s", id, state)
		return nil
	}
	if err := config.SetKey(a.effectiveConfigPath(), "modules."+id+".enabled", strconv.FormatBool(enable)); err != nil {
		return err
	}
	// An enabled username module must be able to load its dataset.
	if err := a.reload(); err != nil {
		// Roll back the persisted toggle if the runtime cannot initialize.
		_ = config.SetKey(a.effectiveConfigPath(), "modules."+id+".enabled", strconv.FormatBool(!enable))
		_ = a.reload()
		return fmt.Errorf("could not apply module change: %w", err)
	}
	state := "enabled"
	if !enable {
		state = "disabled"
	}
	a.ui.Success(a.ui.T("Module updated", "Módulo atualizado"), "%s is now %s", id, state)
	return nil
}
