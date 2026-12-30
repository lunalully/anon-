package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/engine"
	"github.com/lunalully/anon-/internal/terminal"
	"github.com/lunalully/anon-/pkg/models"
)

type interactiveSession struct {
	app    *App
	reader *bufio.Reader
}

func (a *App) runInteractive() error {
	a.interactive = true
	if err := a.ensureInit(); err != nil {
		return err
	}
	ui := a.ui
	ui.Banner(a.version, a.registry.Infos())
	ui.Info(ui.T("Console", "Console"), "%s", ui.T("type a menu number or a full command (for example: user luna --deep). Ctrl+C cancels a running investigation.", "digite um número do menu ou um comando completo (ex.: user luna --deep). Ctrl+C cancela uma investigação em andamento."))
	s := &interactiveSession{app: a, reader: bufio.NewReader(os.Stdin)}
	a.sessionReader = s
	return s.run()
}

func (s *interactiveSession) readLine(prompt string) (string, error) {
	ui := s.app.ui
	fmt.Fprint(ui.Out, prompt)
	line, err := s.reader.ReadString('\n')
	if !ui.TTY {
		fmt.Fprintln(ui.Out)
	}
	line = strings.TrimSpace(line)
	if err != nil {
		if errors.Is(err, io.EOF) {
			if line != "" {
				return line, nil
			}
			return "", io.EOF
		}
		return "", err
	}
	return line, nil
}

func (s *interactiveSession) promptText(label string) (string, error) {
	return s.readLine(s.app.ui.Mid(label))
}

func (s *interactiveSession) askYesNo(label string) (bool, error) {
	line, err := s.promptText(label)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "s", "sim", "1":
		return true, nil
	}
	return false, nil
}

func (s *interactiveSession) printMenu() {
	ui := s.app.ui
	ui.Printf("\n%s\n\n", ui.Neon("ANON > DIGITAL INTELLIGENCE"))
	items := [][2]string{
		{"1", ui.T("Username Search", "Busca por Username")},
		{"2", ui.T("Person Search", "Busca por Pessoa")},
		{"3", ui.T("Email Intelligence", "Inteligência de Email")},
		{"4", ui.T("Social Intelligence", "Inteligência Social")},
		{"5", ui.T("GitHub Intelligence", "Inteligência GitHub")},
		{"6", ui.T("Deep Investigation", "Investigação Profunda")},
		{"7", ui.T("Analyze Results", "Analisar Resultados")},
		{"8", ui.T("Generate Report", "Gerar Relatório")},
		{"9", ui.T("Module Manager", "Gerenciador de Módulos")},
		{"0", ui.T("Exit", "Sair")},
	}
	for _, it := range items {
		ui.Printf("  %s  %s\n", ui.Neon("["+it[0]+"]"), ui.Text(it[1]))
	}
	ui.Printf("\n%s\n", ui.Dim(ui.T("Commands also work here: user luna --deep · person \"Name\" · email a@b.com · analyze ./results · help", "Comandos também funcionam aqui: user luna --deep · person \"Nome\" · email a@b.com · analyze ./results · help")))
}

func (s *interactiveSession) run() error {
	for {
		s.printMenu()
		line, err := s.readLine(s.app.ui.Neon("anon > "))
		if err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(s.app.ui.Out)
				return nil
			}
			return err
		}
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		var derr error
		switch lower {
		case "0", "exit", "quit", "q":
			s.app.ui.Info(s.app.ui.T("Session closed", "Sessão encerrada"), "%s", s.app.ui.T("goodbye", "até breve"))
			return nil
		case "help", "?", "menu":
			continue
		case "1":
			derr = s.menuUsername()
		case "2":
			derr = s.menuPerson()
		case "3":
			derr = s.menuEmail()
		case "4":
			derr = s.menuSocial()
		case "5":
			derr = s.menuGitHub()
		case "6":
			derr = s.menuDeep()
		case "7":
			derr = s.menuAnalyze()
		case "8":
			derr = s.menuReport()
		case "9":
			derr = s.menuModules()
		default:
			args, splitErr := splitArgs(line)
			if splitErr != nil {
				s.app.printErrorTo(s.app.errOut, splitErr)
				continue
			}
			if len(args) > 0 && strings.EqualFold(args[0], "anon") {
				args = args[1:]
			}
			if len(args) == 0 {
				continue
			}
			if args[0] == "interactive" {
				s.app.printErrorTo(s.app.errOut, errors.New("already in interactive mode"))
				continue
			}
			derr = s.runFreeForm(args)
		}
		if derr != nil {
			if errors.Is(derr, io.EOF) {
				fmt.Fprintln(s.app.ui.Out)
				return nil
			}
			var ee *ExitError
			if errors.As(derr, &ee) {
				if ee.Code == 130 {
					// Cancellation was already reported by runInvestigation.
					continue
				}
				if ee.Err != nil {
					s.app.printErrorTo(s.app.errOut, ee.Err)
				}
				continue
			}
			s.app.printErrorTo(s.app.errOut, derr)
		}
	}
}

func (s *interactiveSession) runFreeForm(args []string) error {
	a := s.app
	root := a.newRootCommand()
	root.SetArgs(args)
	root.SetOut(a.out)
	root.SetErr(a.errOut)
	err := root.Execute()
	if err != nil {
		var ee *ExitError
		if errors.As(err, &ee) {
			if ee.Err != nil {
				a.printErrorTo(a.errOut, ee.Err)
			}
			return nil
		}
		return err
	}
	return nil
}

func (s *interactiveSession) askRequired(label string) (string, bool, error) {
	v, err := s.promptText(label)
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(v) == "" {
		s.app.ui.Info(s.app.ui.T("Cancelled", "Cancelado"), "%s", s.app.ui.T("empty input", "entrada vazia"))
		return "", false, nil
	}
	return v, true, nil
}

func (s *interactiveSession) menuUsername() error {
	ui := s.app.ui
	u, ok, err := s.askRequired(ui.T("Username: ", "Username: "))
	if err != nil || !ok {
		return err
	}
	deep, err := s.askYesNo(ui.T("Deep search? [y/N]: ", "Busca profunda? [s/N]: "))
	if err != nil {
		return err
	}
	return s.app.runInvestigation(engine.Request{Kind: engine.KindUser, Query: u, Options: models.RunOptions{Deep: deep}}, false)
}

func (s *interactiveSession) menuPerson() error {
	ui := s.app.ui
	name, ok, err := s.askRequired(ui.T("Full or partial name: ", "Nome completo ou parcial: "))
	if err != nil || !ok {
		return err
	}
	deep, err := s.askYesNo(ui.T("Deep search? [y/N]: ", "Busca profunda? [s/N]: "))
	if err != nil {
		return err
	}
	return s.app.runInvestigation(engine.Request{Kind: engine.KindPerson, Query: name, Options: models.RunOptions{Deep: deep}}, false)
}

func (s *interactiveSession) menuEmail() error {
	ui := s.app.ui
	email, ok, err := s.askRequired(ui.T("Email address: ", "Endereço de email: "))
	if err != nil || !ok {
		return err
	}
	deep, err := s.askYesNo(ui.T("Deep search? [y/N]: ", "Busca profunda? [s/N]: "))
	if err != nil {
		return err
	}
	return s.app.runInvestigation(engine.Request{Kind: engine.KindEmail, Query: email, Options: models.RunOptions{Deep: deep}}, false)
}

func (s *interactiveSession) menuSocial() error {
	ui := s.app.ui
	u, ok, err := s.askRequired(ui.T("Username for social APIs: ", "Username para APIs sociais: "))
	if err != nil || !ok {
		return err
	}
	return s.app.runInvestigation(engine.Request{Kind: engine.KindSocial, Query: u}, false)
}

func (s *interactiveSession) menuGitHub() error {
	ui := s.app.ui
	u, ok, err := s.askRequired(ui.T("GitHub username: ", "Username do GitHub: "))
	if err != nil || !ok {
		return err
	}
	deep, err := s.askYesNo(ui.T("Include public events? [y/N]: ", "Incluir eventos públicos? [s/N]: "))
	if err != nil {
		return err
	}
	return s.app.runInvestigation(engine.Request{Kind: engine.KindGitHub, Query: u, Options: models.RunOptions{Deep: deep}}, false)
}

func (s *interactiveSession) menuDeep() error {
	ui := s.app.ui
	target, ok, err := s.askRequired(ui.T("Target (username, person name or email): ", "Alvo (username, nome de pessoa ou email): "))
	if err != nil || !ok {
		return err
	}
	return s.app.runInvestigation(engine.Request{Kind: "deep", Query: target}, false)
}

func (s *interactiveSession) menuAnalyze() error {
	ui := s.app.ui
	ref, err := s.promptText(ui.T("Path, investigation ID or target [./results]: ", "Caminho, ID de investigação ou alvo [./results]: "))
	if err != nil {
		return err
	}
	if ref == "" {
		ref = "./results"
	}
	return s.app.runAnalyze(ref, "", false)
}

func (s *interactiveSession) menuReport() error {
	ui := s.app.ui
	ref, ok, err := s.askRequired(ui.T("Target or investigation ID: ", "Alvo ou ID da investigação: "))
	if err != nil || !ok {
		return err
	}
	return s.app.runReport(ref, "txt", "", false)
}

func (s *interactiveSession) menuModules() error {
	for {
		a := s.app
		ui := a.ui
		infos := a.registry.Infos()
		ui.Section(ui.T("MODULE MANAGER", "GERENCIADOR DE MÓDULOS"))
		rows := make([][]string, 0, len(infos))
		for _, m := range infos {
			state := "ENABLED"
			if !m.Enabled {
				state = "DISABLED"
			}
			rows = append(rows, []string{m.ID, state, terminal.ModuleTitle(m.ID), fmt.Sprintf("%d", concurrencyFor(a.cfg, m.ID))})
		}
		ui.Table([]string{ui.T("ID", "ID"), ui.T("STATUS", "ESTADO"), ui.T("NAME", "NOME"), ui.T("CONCURRENCY", "CONCORRÊNCIA")}, rows)
		ui.Printf("\n%s\n", ui.Dim(ui.T("actions: enable <id> · disable <id> · toggle <id> · back", "ações: enable <id> · disable <id> · toggle <id> · back")))
		line, err := s.readLine(ui.Neon("modules > "))
		if err != nil {
			return err
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "0", "back", "exit", "q":
			return nil
		case "help", "?":
			ui.Info(ui.T("Usage", "Uso"), "%s", ui.T("enable <id>, disable <id>, toggle <id>, back", "enable <id>, disable <id>, toggle <id>, back"))
		case "enable", "disable":
			if len(fields) < 2 {
				a.printErrorTo(a.errOut, errors.New("module id is required"))
				continue
			}
			if err := a.setModuleEnabled(fields[1], strings.EqualFold(fields[0], "enable")); err != nil {
				a.printErrorTo(a.errOut, err)
			}
		case "toggle":
			if len(fields) < 2 {
				a.printErrorTo(a.errOut, errors.New("module id is required"))
				continue
			}
			id := strings.ToLower(fields[1])
			info, ok := a.registry.Info(id)
			if !ok {
				a.printErrorTo(a.errOut, fmt.Errorf("unknown module %q", id))
				continue
			}
			if err := a.setModuleEnabled(id, !info.Enabled); err != nil {
				a.printErrorTo(a.errOut, err)
			}
		default:
			a.printErrorTo(a.errOut, fmt.Errorf("unknown module-manager action %q", fields[0]))
		}
	}
}

func concurrencyFor(cfg *config.Config, id string) int {
	switch id {
	case "username":
		return cfg.Modules.Username.MaxConcurrency
	case "person":
		return cfg.Modules.Person.MaxConcurrency
	case "email":
		return cfg.Modules.Email.MaxConcurrency
	case "social":
		return cfg.Modules.Social.MaxConcurrency
	case "github":
		return cfg.Modules.GitHub.MaxConcurrency
	case "web":
		return cfg.Modules.Web.MaxConcurrency
	case "correlation":
		return cfg.Modules.Correlation.MaxConcurrency
	default:
		return 1
	}
}

// splitArgs is a small shell-like tokenizer supporting single and double
// quotes and backslash escapes. It does not expand variables or globs.
func splitArgs(line string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inSingle, inDouble, escaped, hasToken := false, false, false, false
	flush := func() {
		if hasToken {
			args = append(args, cur.String())
			cur.Reset()
			hasToken = false
		}
	}
	for _, r := range line {
		switch {
		case escaped:
			cur.WriteRune(r)
			hasToken = true
			escaped = false
		case r == '\\' && !inSingle:
			escaped = true
			hasToken = true
		case r == '\'' && !inDouble:
			inSingle = !inSingle
			hasToken = true
		case r == '"' && !inSingle:
			inDouble = !inDouble
			hasToken = true
		case (r == ' ' || r == '\t') && !inSingle && !inDouble:
			flush()
		default:
			cur.WriteRune(r)
			hasToken = true
		}
	}
	if escaped {
		cur.WriteRune('\\')
	}
	if inSingle || inDouble {
		return nil, errors.New("unterminated quote in command")
	}
	flush()
	return args, nil
}
