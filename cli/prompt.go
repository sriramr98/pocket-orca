package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/huh"
)

type promptOption struct {
	Label string
	Value string
}

type initPrompter interface {
	MultiSelect(title, description string, options []promptOption, defaults []string) ([]string, error)
	Select(title, description string, options []promptOption, defaultVal string) (string, error)
	Confirm(title, description string, defaultYes bool) (bool, error)
	Input(title, description, placeholder, defaultVal string, validate func(string) error) (string, error)
	SecretInput(title, description, placeholder string) (string, error)
}

func isInteractiveTTY(in io.Reader, out io.Writer) bool {
	inFile, okIn := in.(*os.File)
	outFile, okOut := out.(*os.File)
	if !okIn || !okOut {
		return false
	}
	inInfo, errIn := inFile.Stat()
	outInfo, errOut := outFile.Stat()
	if errIn != nil || errOut != nil {
		return false
	}
	return (inInfo.Mode()&os.ModeCharDevice) != 0 && (outInfo.Mode()&os.ModeCharDevice) != 0
}

type huhPrompter struct {
	in  io.Reader
	out io.Writer
}

func (p *huhPrompter) MultiSelect(title, description string, options []promptOption, defaults []string) ([]string, error) {
	defaultSet := make(map[string]bool, len(defaults))
	for _, d := range defaults {
		defaultSet[d] = true
	}

	huhOpts := make([]huh.Option[string], 0, len(options))
	for _, opt := range options {
		o := huh.NewOption(opt.Label, opt.Value)
		if defaultSet[opt.Value] {
			o = o.Selected(true)
		}
		huhOpts = append(huhOpts, o)
	}

	var selected []string
	field := huh.NewMultiSelect[string]().
		Title(title).
		Description(description).
		Options(huhOpts...).
		Value(&selected)

	form := huh.NewForm(huh.NewGroup(field)).
		WithInput(p.in).
		WithOutput(p.out)
	if err := form.Run(); err != nil {
		return nil, err
	}
	return selected, nil
}

func (p *huhPrompter) Select(title, description string, options []promptOption, defaultVal string) (string, error) {
	huhOpts := make([]huh.Option[string], 0, len(options))
	for _, opt := range options {
		huhOpts = append(huhOpts, huh.NewOption(opt.Label, opt.Value))
	}

	val := defaultVal
	field := huh.NewSelect[string]().
		Title(title).
		Description(description).
		Options(huhOpts...).
		Value(&val)

	form := huh.NewForm(huh.NewGroup(field)).
		WithInput(p.in).
		WithOutput(p.out)
	if err := form.Run(); err != nil {
		return "", err
	}
	return val, nil
}

func (p *huhPrompter) Confirm(title, description string, defaultYes bool) (bool, error) {
	val := defaultYes
	field := huh.NewConfirm().
		Title(title).
		Description(description).
		Affirmative("Yes").
		Negative("No").
		Value(&val)

	form := huh.NewForm(huh.NewGroup(field)).
		WithInput(p.in).
		WithOutput(p.out)
	if err := form.Run(); err != nil {
		return false, err
	}
	return val, nil
}

func (p *huhPrompter) Input(title, description, placeholder, defaultVal string, validate func(string) error) (string, error) {
	val := defaultVal
	field := huh.NewInput().
		Title(title).
		Description(description).
		Placeholder(placeholder).
		Value(&val)
	if validate != nil {
		field = field.Validate(validate)
	}

	form := huh.NewForm(huh.NewGroup(field)).
		WithInput(p.in).
		WithOutput(p.out)
	if err := form.Run(); err != nil {
		return "", err
	}
	return val, nil
}

func (p *huhPrompter) SecretInput(title, description, placeholder string) (string, error) {
	var val string
	field := huh.NewInput().
		Title(title).
		Description(description).
		Placeholder(placeholder).
		EchoMode(huh.EchoModePassword).
		Value(&val)

	form := huh.NewForm(huh.NewGroup(field)).
		WithInput(p.in).
		WithOutput(p.out)
	if err := form.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(val), nil
}

type linePrompter struct {
	reader *bufio.Reader
	out    io.Writer
}

func newLinePrompter(in io.Reader, out io.Writer) *linePrompter {
	if in == nil {
		in = strings.NewReader("")
	}
	if out == nil {
		out = io.Discard
	}
	reader, ok := in.(*bufio.Reader)
	if !ok {
		reader = bufio.NewReader(in)
	}
	return &linePrompter{
		reader: reader,
		out:    out,
	}
}

func (p *linePrompter) MultiSelect(title, description string, options []promptOption, defaults []string) ([]string, error) {
	defaultSet := make(map[string]bool, len(defaults))
	for _, d := range defaults {
		defaultSet[d] = true
	}

	fmt.Fprintln(p.out, title)
	if strings.TrimSpace(description) != "" {
		fmt.Fprintln(p.out, description)
	}
	for i, opt := range options {
		if defaultSet[opt.Value] {
			fmt.Fprintf(p.out, "  %d) %s [default]\n", i+1, opt.Label)
		} else {
			fmt.Fprintf(p.out, "  %d) %s\n", i+1, opt.Label)
		}
	}

	for {
		fmt.Fprint(p.out, `Select numbers or names separated by commas (Enter for defaults, "none" for none): `)
		line, err := p.reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			out := make([]string, len(defaults))
			copy(out, defaults)
			return out, nil
		}
		if strings.EqualFold(trimmed, "none") {
			return nil, nil
		}
		parsed, parseErr := parseMultiSelectInput(trimmed, options)
		if parseErr == nil {
			return parsed, nil
		}
		if errors.Is(err, io.EOF) {
			return nil, parseErr
		}
		fmt.Fprintln(p.out, parseErr.Error())
	}
}

func parseMultiSelectInput(raw string, options []promptOption) ([]string, error) {
	valueByLower := make(map[string]string, len(options))
	for _, opt := range options {
		valueByLower[strings.ToLower(opt.Value)] = opt.Value
	}

	seen := make(map[string]bool)
	var selected []string
	for _, part := range strings.Split(raw, ",") {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		var resolved string
		if idx, err := strconv.Atoi(token); err == nil {
			if idx < 1 || idx > len(options) {
				return nil, fmt.Errorf("invalid choice number %d (expected 1-%d)", idx, len(options))
			}
			resolved = options[idx-1].Value
		} else if val, ok := valueByLower[strings.ToLower(token)]; ok {
			resolved = val
		} else {
			return nil, fmt.Errorf("unknown choice %q", token)
		}
		if !seen[resolved] {
			seen[resolved] = true
			selected = append(selected, resolved)
		}
	}
	return selected, nil
}

func (p *linePrompter) Select(title, description string, options []promptOption, defaultVal string) (string, error) {
	fmt.Fprintln(p.out, title)
	if strings.TrimSpace(description) != "" {
		fmt.Fprintln(p.out, description)
	}
	for i, opt := range options {
		if opt.Value == defaultVal {
			fmt.Fprintf(p.out, "  %d) %s [default]\n", i+1, opt.Label)
		} else {
			fmt.Fprintf(p.out, "  %d) %s\n", i+1, opt.Label)
		}
	}

	valueByLower := make(map[string]string, len(options))
	for _, opt := range options {
		valueByLower[strings.ToLower(opt.Value)] = opt.Value
	}

	for {
		fmt.Fprint(p.out, "Select number or value (Enter for default): ")
		line, err := p.reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			return defaultVal, nil
		}
		if idx, convErr := strconv.Atoi(trimmed); convErr == nil {
			if idx >= 1 && idx <= len(options) {
				return options[idx-1].Value, nil
			}
		} else if val, ok := valueByLower[strings.ToLower(trimmed)]; ok {
			return val, nil
		}
		if errors.Is(err, io.EOF) {
			return "", fmt.Errorf("invalid choice %q", trimmed)
		}
		fmt.Fprintf(p.out, "Unknown choice %q.\n", trimmed)
	}
}

func (p *linePrompter) Confirm(title, description string, defaultYes bool) (bool, error) {
	if strings.TrimSpace(description) != "" {
		fmt.Fprintln(p.out, description)
	}
	hint := "[y/N]"
	if defaultYes {
		hint = "[Y/n]"
	}

	for {
		fmt.Fprintf(p.out, "%s %s: ", title, hint)
		line, err := p.reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		trimmed := strings.ToLower(strings.TrimSpace(line))
		switch trimmed {
		case "":
			return defaultYes, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		default:
			if errors.Is(err, io.EOF) {
				return false, fmt.Errorf("invalid answer %q: expected yes or no", trimmed)
			}
			fmt.Fprintln(p.out, "Enter y or n.")
		}
	}
}

func (p *linePrompter) Input(title, description, _ string, defaultVal string, validate func(string) error) (string, error) {
	if strings.TrimSpace(description) != "" {
		fmt.Fprintln(p.out, description)
	}
	for {
		if defaultVal != "" {
			fmt.Fprintf(p.out, "%s [%s]: ", title, defaultVal)
		} else {
			fmt.Fprintf(p.out, "%s: ", title)
		}
		line, err := p.reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		val := strings.TrimSpace(line)
		if val == "" {
			val = defaultVal
		}
		if validate != nil {
			if vErr := validate(val); vErr != nil {
				if errors.Is(err, io.EOF) {
					return "", vErr
				}
				fmt.Fprintln(p.out, vErr.Error())
				continue
			}
		}
		return val, nil
	}
}

func (p *linePrompter) SecretInput(title, description, _ string) (string, error) {
	if strings.TrimSpace(description) != "" {
		fmt.Fprintln(p.out, description)
	}
	fmt.Fprintf(p.out, "%s (leave empty to skip): ", title)
	line, err := p.reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
