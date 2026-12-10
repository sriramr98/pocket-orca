package manifest

import "strings"

// ConfigurationPlan is the pure, provider-neutral set of operations the Host
// CLI applies to Host State to realize a Configuration. It is deterministic and
// carries no secrets or provider-specific fields.
type ConfigurationPlan struct {
	GitIdentity GitIdentity
	Dotfiles    string
}

// ConfigurationPlan returns the pure operations that realize this Manifest's
// Configuration in Host State.
func (m Manifest) ConfigurationPlan() ConfigurationPlan {
	if m.Configuration == nil {
		return ConfigurationPlan{}
	}
	var plan ConfigurationPlan
	if m.Configuration.Git != nil {
		plan.GitIdentity = *m.Configuration.Git
	}
	plan.Dotfiles = m.Configuration.Dotfiles
	return plan
}

// RenderScript renders the plan as a POSIX shell script the Host CLI runs on
// the Orca Host over the existing SSH control path. It is empty when the plan
// has nothing to apply.
func (p ConfigurationPlan) RenderScript() string {
	var lines []string
	if p.GitIdentity.Name != "" {
		lines = append(lines, "git config --global user.name "+shellQuote(p.GitIdentity.Name))
	}
	if p.GitIdentity.Email != "" {
		lines = append(lines, "git config --global user.email "+shellQuote(p.GitIdentity.Email))
	}
	if p.Dotfiles != "" {
		lines = append(lines, `[ -d "$HOME/.dotfiles" ] || git clone `+shellQuote(p.Dotfiles)+` "$HOME/.dotfiles"`)
	}
	return strings.Join(lines, "\n")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
