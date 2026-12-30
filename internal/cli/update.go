package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lunalully/anon-/internal/terminal"
)

const updateRepo = "lunalully/anon-"

type releaseInfo struct {
	Current         string   `json:"current"`
	Latest          string   `json:"latest,omitempty"`
	UpdateAvailable bool     `json:"update_available"`
	ReleaseURL      string   `json:"release_url,omitempty"`
	PublishedAt     string   `json:"published_at,omitempty"`
	Notes           string   `json:"notes,omitempty"`
	Assets          []string `json:"assets,omitempty"`
	Note            string   `json:"note,omitempty"`
	Repo            string   `json:"repo"`
}

func (a *App) newUpdateCommand() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Check GitHub Releases for a newer ANON version",
		Long:  "Checks the latest published GitHub Release for " + updateRepo + ".\nFor a private repository or high GitHub API limits, configure api_keys.github\nor GITHUB_TOKEN. The command only reports available updates; it never\ndownloads or executes binaries automatically.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runUpdateCheck(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit update check result as JSON")
	return cmd
}

func parseVersionParts(v string) []int {
	v = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(v), "v"))
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	out := make([]int, 3)
	for i := 0; i < len(parts) && i < 3; i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}

// compareVersions returns 1 if a>b, -1 if a<b, 0 if equal (semver core).
func compareVersions(a, b string) int {
	pa, pb := parseVersionParts(a), parseVersionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
	}
	return 0
}

func (a *App) runUpdateCheck(jsonOut bool) error {
	cfg, err := a.loadConfigLight()
	if err != nil {
		return err
	}
	result := releaseInfo{Current: a.version, Repo: updateRepo}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	url := "https://api.github.com/repos/" + updateRepo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ANON/"+a.version+" (+https://github.com/"+updateRepo+")")
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token := strings.TrimSpace(cfg.APIKeys.GitHub); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("update check failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	switch resp.StatusCode {
	case http.StatusOK:
		var payload struct {
			TagName     string `json:"tag_name"`
			HTMLURL     string `json:"html_url"`
			PublishedAt string `json:"published_at"`
			Body        string `json:"body"`
			Draft       bool   `json:"draft"`
			Prerelease  bool   `json:"prerelease"`
			Assets      []struct {
				Name string `json:"name"`
			} `json:"assets"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return errors.New("update check failed: unreadable GitHub response")
		}
		result.Latest = strings.TrimPrefix(strings.TrimSpace(payload.TagName), "v")
		result.ReleaseURL = payload.HTMLURL
		result.PublishedAt = payload.PublishedAt
		result.Notes = strings.TrimSpace(payload.Body)
		for _, asset := range payload.Assets {
			result.Assets = append(result.Assets, asset.Name)
		}
		result.UpdateAvailable = compareVersions(result.Latest, a.version) > 0
		if result.Latest == "" {
			result.Note = "latest release has no tag name"
		} else if payload.Draft {
			result.Note = "latest release is marked as draft"
		} else if payload.Prerelease {
			result.Note = "latest release is marked as prerelease"
		}
	case http.StatusNotFound:
		result.Note = "no published release found (the repository may be private or have no releases yet)"
	case http.StatusUnauthorized:
		return errors.New("update check failed: GitHub token rejected (HTTP 401)")
	case http.StatusForbidden, http.StatusTooManyRequests:
		return errors.New("update check failed: GitHub API rate limit or access denied (configure api_keys.github / GITHUB_TOKEN)")
	default:
		return fmt.Errorf("update check failed: GitHub API returned HTTP %d", resp.StatusCode)
	}

	if jsonOut {
		return writeJSON(a.out, result)
	}
	// Update checks do not initialize the database/modules, so build a UI from
	// the loaded configuration when needed.
	ui := a.ui
	if ui == nil {
		ui = terminal.NewUI(a.out, a.errOut, terminal.Options{
			Color: cfg.UI.Color && !a.noColor, Animations: cfg.UI.Animations,
			Spinner: cfg.UI.Spinner, Compact: cfg.UI.Compact, Language: cfg.Language,
		})
	}
	ui.CompactHeader("UPDATE CHECK", updateRepo)
	ui.KV(ui.T("Current version", "Versão atual"), ui.Bright("v"+a.version))
	switch {
	case result.Latest == "":
		ui.Info(ui.T("No release data", "Sem dados de release"), "%s", result.Note)
		ui.Info(ui.T("Hint", "Dica"), "%s", ui.T("for private repositories, configure api_keys.github or GITHUB_TOKEN", "para repositórios privados, configure api_keys.github ou GITHUB_TOKEN"))
	case result.UpdateAvailable:
		ui.KV(ui.T("Latest release", "Última release"), ui.Neon("v"+result.Latest))
		ui.Success(ui.T("UPDATE AVAILABLE", "ATUALIZAÇÃO DISPONÍVEL"), "%s", ui.T("a newer version is published on GitHub Releases", "uma versão mais nova está publicada no GitHub Releases"))
		if result.ReleaseURL != "" {
			ui.KV(ui.T("Release URL", "URL da release"), ui.Text(result.ReleaseURL))
		}
		if len(result.Assets) > 0 {
			ui.KV(ui.T("Assets", "Arquivos"), ui.Text(strings.Join(result.Assets, ", ")))
		}
		if result.Notes != "" {
			ui.Printf("\n%s\n", ui.Muted(result.Notes))
		}
	default:
		ui.KV(ui.T("Latest release", "Última release"), ui.Text("v"+result.Latest))
		ui.Success(ui.T("UP TO DATE", "ATUALIZADO"), "%s", ui.T("no newer published release was found", "nenhuma release publicada mais nova foi encontrada"))
	}
	return nil
}
