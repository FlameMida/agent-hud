package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type initCmdParams struct {
	Detect              bool
	Apply               bool
	HostFilter          string
	HostsFlag           string
	HostsChanged        bool
	ReplaceHostsFlag    string
	ReplaceHostsChanged bool
	Preset              string
	Theme               string
	PathStyle           string
	Locale              string
	HUDLocale           string
	Icons               string
	ValueFormat         string
	BarStyle            string
	Currency            string
	PackageDir          string
	NoInstallBin        bool
	NoModifyPath        bool
	NoSkill             bool
	ExpectedSHA         string
	CheckSHA256         bool
	ExplicitConfigFlags bool
	CWDFlag             string
	CWD                 string
	AsJSON              bool
}

func (r *Runner) execInit(ctx context.Context, p initCmdParams, stdout, stderr io.Writer, env map[string]string) int {
	emitErr := func(code, msg string, exitCode int) int {
		if p.AsJSON {
			writeJSONError(stdout, code, msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return exitCode
	}

	if p.Detect == p.Apply {
		return emitErr("invalid_args", "exactly one of --detect or --apply must be specified", 2)
	}
	if r.deps.Init == nil {
		return emitErr("unavailable", "init service unavailable", 1)
	}

	if p.Detect {
		rep, err := r.deps.Init.Detect(ctx, port.InitDetectRequest{
			HostFilter: p.HostFilter,
			CWD:        p.CWD,
			Env:        env,
		})
		if err != nil {
			return emitErr("invalid_args", err.Error(), 2)
		}
		if p.AsJSON {
			enc, _ := json.MarshalIndent(rep, "", "  ")
			if stdout != nil {
				_, _ = fmt.Fprintln(stdout, string(enc))
			}
			return 0
		}
		if stdout != nil {
			_, _ = fmt.Fprintf(stdout, "binary: stable=%s exists=%v in_path=%v shadowed=%v\n",
				rep.Binary.StablePath, rep.Binary.StableExists, rep.Binary.InPath, rep.Binary.PathShadowed)
			if rep.Binary.PathGuidance != "" {
				_, _ = fmt.Fprintf(stdout, "path guidance (%s): %s\n", rep.Binary.Shell, rep.Binary.PathGuidance)
			}
			_, _ = fmt.Fprintf(stdout, "config: %s exists=%v valid=%v\n",
				rep.Config.GlobalPath, rep.Config.GlobalExists, rep.Config.GlobalValid)
			for _, h := range rep.Hosts {
				_, _ = fmt.Fprintf(stdout, "  %-6s detected=%v wired=%v foreign=%v recommended=%v\n",
					h.Host, h.Detected, h.Wired, h.ForeignOwner, h.RecommendedSelect)
			}
		}
		return 0
	}

	selector := "detected"
	var hosts []string
	if p.HostsChanged {
		raw := strings.ToLower(strings.TrimSpace(p.HostsFlag))
		switch raw {
		case "detected", "all", "none":
			selector = raw
		default:
			selector = "explicit"
			hosts = splitCSVHosts(p.HostsFlag)
		}
	}
	var replaceHosts []string
	if p.ReplaceHostsChanged {
		replaceHosts = splitCSVHosts(p.ReplaceHostsFlag)
	}

	rep, exitCode, err := r.deps.Init.Apply(ctx, port.InitApplyRequest{
		Hosts:               hosts,
		HostSelector:        selector,
		ReplaceHosts:        replaceHosts,
		Preset:              p.Preset,
		Theme:               p.Theme,
		PathStyle:           p.PathStyle,
		Locale:              p.Locale,
		HUDLocale:           p.HUDLocale,
		Icons:               p.Icons,
		ValueFormat:         p.ValueFormat,
		BarStyle:            p.BarStyle,
		Currency:            p.Currency,
		PackageDir:          p.PackageDir,
		NoInstallBinary:     p.NoInstallBin,
		NoModifyPath:        p.NoModifyPath,
		NoSkill:             p.NoSkill,
		CheckSHA256:         p.CheckSHA256,
		ExpectedSHA256:      p.ExpectedSHA,
		CWD:                 p.CWD,
		Env:                 env,
		ExplicitConfigFlags: p.ExplicitConfigFlags,
	})

	if p.AsJSON {
		if exitCode == 2 {
			code := rep.ErrorCode
			if code == "" {
				code = "invalid_args"
			}
			msg := rep.Error
			if msg == "" && err != nil {
				msg = err.Error()
			}
			writeJSONError(stdout, code, msg)
			return 2
		}
		enc, _ := json.MarshalIndent(rep, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return exitCode
	}

	if err != nil {
		if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
		}
		return exitCode
	}
	if stdout != nil {
		_, _ = fmt.Fprintf(stdout, "init ok (binary=%s config=%s)\n", rep.Binary.Action, rep.ConfigAction)
		for _, h := range rep.Hosts {
			_, _ = fmt.Fprintf(stdout, "  %-6s %s\n", h.Host, h.Status)
		}
		if rep.Binary.PathGuidance != "" {
			_, _ = fmt.Fprintf(stdout, "path guidance (%s): %s\n", rep.Binary.Shell, rep.Binary.PathGuidance)
		}
	}
	if stderr != nil {
		for _, h := range rep.Hosts {
			if h.SkillStatus == "error" {
				_, _ = fmt.Fprintf(stderr, "warning: managed skill sync failed for %s: %s\n", h.Host, layout.RedactText(h.SkillError))
			}
		}
	}
	return exitCode
}

func splitCSVHosts(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.ToLower(strings.TrimSpace(p))
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
