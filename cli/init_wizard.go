package main

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/hosted-orca/cli/manifest"
	"github.com/hosted-orca/cli/userconfig"
)

var initHarnessCatalog = []promptOption{
	{Label: "Claude Code (claude-code)", Value: "claude-code"},
	{Label: "OpenCode (opencode)", Value: "opencode"},
}

var openCodeProviderOptions = []promptOption{
	{Label: "Anthropic (ANTHROPIC_API_KEY)", Value: "ANTHROPIC_API_KEY"},
	{Label: "OpenAI (OPENAI_API_KEY)", Value: "OPENAI_API_KEY"},
	{Label: "Google Gemini (GEMINI_API_KEY)", Value: "GEMINI_API_KEY"},
	{Label: "Skip (sign in later)", Value: ""},
}

var openCodeProviderSpecs = map[string]struct {
	filename    string
	placeholder string
}{
	"ANTHROPIC_API_KEY": {filename: "anthropic-api-key", placeholder: "sk-ant-..."},
	"OPENAI_API_KEY":    {filename: "openai-api-key", placeholder: "sk-..."},
	"GEMINI_API_KEY":    {filename: "gemini-api-key", placeholder: "AIza..."},
}

type initDefaults struct {
	GitName  string
	GitEmail string
}

type initSecret struct {
	Name     string
	Type     string
	Filename string
	Value    string
}

type initResult struct {
	Harnesses map[string]string
	GitName   string
	GitEmail  string
	Secrets   []initSecret
}

func defaultInitResult(defaults initDefaults) initResult {
	return initResult{
		Harnesses: map[string]string{
			"claude-code": "latest",
		},
		GitName:  firstNonEmpty(defaults.GitName, "Your Name"),
		GitEmail: firstNonEmpty(defaults.GitEmail, "you@example.com"),
	}
}

func runInitWizard(p initPrompter, defaults initDefaults) (initResult, error) {
	res := initResult{
		Harnesses: map[string]string{},
	}

	selectedHarnesses, err := p.MultiSelect(
		"Select agent harnesses to install",
		"Installed on your Orca Host via npm.",
		initHarnessCatalog,
		[]string{"claude-code"},
	)
	if err != nil {
		return initResult{}, err
	}

	hasClaude := false
	hasOpenCode := false
	for _, h := range selectedHarnesses {
		res.Harnesses[h] = "latest"
		if h == "claude-code" {
			hasClaude = true
		}
		if h == "opencode" {
			hasOpenCode = true
		}
	}

	enteredSecrets := map[string]bool{}
	if hasClaude {
		val, err := p.SecretInput(
			"Anthropic API key (ANTHROPIC_API_KEY)",
			fmt.Sprintf("Saved to %s. Leave empty to sign in interactively later.", userconfig.SecretDisplayPath("anthropic-api-key")),
			"sk-ant-...",
		)
		if err != nil {
			return initResult{}, err
		}
		if val != "" {
			res.Secrets = append(res.Secrets, initSecret{
				Name:     "ANTHROPIC_API_KEY",
				Type:     "api-key",
				Filename: "anthropic-api-key",
				Value:    val,
			})
			enteredSecrets["ANTHROPIC_API_KEY"] = true
		}
	}

	if hasOpenCode {
		choice, err := p.Select(
			"Select OpenCode provider credential",
			"Choose an API key to save now, or skip to sign in later.",
			openCodeProviderOptions,
			"",
		)
		if err != nil {
			return initResult{}, err
		}
		if choice != "" && !enteredSecrets[choice] {
			spec := openCodeProviderSpecs[choice]
			val, err := p.SecretInput(
				fmt.Sprintf("Provider API key (%s)", choice),
				fmt.Sprintf("Saved to %s. Leave empty to skip.", userconfig.SecretDisplayPath(spec.filename)),
				spec.placeholder,
			)
			if err != nil {
				return initResult{}, err
			}
			if val != "" {
				res.Secrets = append(res.Secrets, initSecret{
					Name:     choice,
					Type:     "api-key",
					Filename: spec.filename,
					Value:    val,
				})
				enteredSecrets[choice] = true
			}
		}
	}

	gitNameDefault := firstNonEmpty(defaults.GitName, "Your Name")
	gitEmailDefault := firstNonEmpty(defaults.GitEmail, "you@example.com")

	name, err := p.Input(
		"Git user.name",
		"Used for commits on your Orca Host.",
		gitNameDefault,
		gitNameDefault,
		requireNonEmpty("Git user.name"),
	)
	if err != nil {
		return initResult{}, err
	}
	res.GitName = strings.TrimSpace(name)

	email, err := p.Input(
		"Git user.email",
		"Used for commits on your Orca Host.",
		gitEmailDefault,
		gitEmailDefault,
		validateSimpleEmail,
	)
	if err != nil {
		return initResult{}, err
	}
	res.GitEmail = strings.TrimSpace(email)

	ghPAT, err := p.SecretInput(
		"GitHub PAT (GH_TOKEN)",
		"Create a fine-grained PAT with Contents & Pull requests read/write: https://github.com/settings/personal-access-tokens/new?name=hosted-orca-host&contents=write&pull_requests=write",
		"github_pat_...",
	)
	if err != nil {
		return initResult{}, err
	}
	if ghPAT != "" {
		res.Secrets = append(res.Secrets, initSecret{
			Name:     "GH_TOKEN",
			Type:     "pat",
			Filename: "gh-token",
			Value:    ghPAT,
		})
	}

	return res, nil
}

func renderHostManifestYAML(res initResult) (string, error) {
	var b strings.Builder
	b.WriteString("# Host Manifest for Hosted Orca (see README.md and examples/host.yaml for all options).\n")
	b.WriteString(`version: "1"` + "\n\n")

	if len(res.Harnesses) > 0 {
		b.WriteString("toolchain:\n")
		b.WriteString("  # Agent harnesses installed via npm (claude-code | opencode).\n")
		b.WriteString("  harnesses:\n")
		for _, name := range sortedKeys(res.Harnesses) {
			b.WriteString(fmt.Sprintf("    %s: %s\n", name, res.Harnesses[name]))
		}
		b.WriteString("\n  # Optional: add languages, SDKs, or custom build commands manually:\n")
		b.WriteString("  # languages:           # installed via mise (pinned versions required)\n")
		b.WriteString("  #   go: \"1.27.1\"\n")
		b.WriteString("  #   node: \"22\"\n")
		b.WriteString("  #   python: \"3.12\"\n")
		b.WriteString("  # sdks:\n")
		b.WriteString("  #   flutter: \"3.44.2\"\n")
		b.WriteString("  #   android:\n")
		b.WriteString("  #     platforms: [\"35\"]\n")
		b.WriteString("  #     build-tools: [\"35.0.0\"]\n")
		b.WriteString("  # run:\n")
		b.WriteString("  #   - \"curl -fsSL https://example.com/install.sh | sh\"\n")
	} else {
		b.WriteString("# Optional toolchain baked into the Orca Host container image:\n")
		b.WriteString("# toolchain:\n")
		b.WriteString("#   harnesses:\n")
		b.WriteString("#     claude-code: latest\n")
		b.WriteString("#   languages:           # installed via mise (pinned versions required)\n")
		b.WriteString("#     go: \"1.27.1\"\n")
		b.WriteString("#     node: \"22\"\n")
		b.WriteString("#   sdks:\n")
		b.WriteString("#     flutter: \"3.44.2\"\n")
		b.WriteString("#   run:\n")
		b.WriteString("#     - \"curl -fsSL https://example.com/install.sh | sh\"\n")
	}

	b.WriteString("\n# Non-secret settings applied to persistent Host State.\n")
	b.WriteString("configuration:\n")
	b.WriteString("  git:\n")
	b.WriteString(fmt.Sprintf("    name: %s\n", strconv.Quote(res.GitName)))
	b.WriteString(fmt.Sprintf("    email: %s\n", strconv.Quote(res.GitEmail)))
	b.WriteString("  # dotfiles: \"https://github.com/you/dotfiles\"\n")

	b.WriteString("\n")
	if len(res.Secrets) > 0 {
		b.WriteString("# Local secret files synced to Fly secrets and Host State during `orca-host deploy`.\n")
		b.WriteString("credentials:\n")
		for _, s := range res.Secrets {
			b.WriteString(fmt.Sprintf("  - name: %s\n", strconv.Quote(s.Name)))
			b.WriteString(fmt.Sprintf("    type: %s\n", strconv.Quote(s.Type)))
			b.WriteString(fmt.Sprintf("    path: %s\n", strconv.Quote(userconfig.SecretDisplayPath(s.Filename))))
		}
	} else {
		b.WriteString("# Local secret files synced to Fly secrets and Host State during `orca-host deploy`:\n")
		b.WriteString("# credentials:\n")
		b.WriteString("#   - name: \"GH_TOKEN\"\n")
		b.WriteString("#     type: \"pat\"\n")
		b.WriteString("#     path: \"~/.config/hosted-orca/secrets/gh-token\"\n")
		b.WriteString("#   - name: \"ANTHROPIC_API_KEY\"\n")
		b.WriteString("#     type: \"api-key\"\n")
		b.WriteString("#     path: \"~/.config/hosted-orca/secrets/anthropic-api-key\"\n")
	}

	rendered := b.String()
	if _, err := manifest.Parse([]byte(rendered)); err != nil {
		return "", fmt.Errorf("validate generated Host Manifest: %w", err)
	}
	return rendered, nil
}

func requireNonEmpty(label string) func(string) error {
	return func(val string) error {
		if strings.TrimSpace(val) == "" {
			return fmt.Errorf("%s is required", label)
		}
		return nil
	}
}

func validateSimpleEmail(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return errors.New("enter a valid email address")
	}
	at := strings.IndexByte(trimmed, '@')
	if at <= 0 || at == len(trimmed)-1 || strings.IndexByte(trimmed[at+1:], '@') != -1 {
		return errors.New("enter a valid email address")
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
