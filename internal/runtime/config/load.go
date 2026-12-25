package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Setting is one declared setting, as the documentation shows it.
type Setting struct {
	Name, Env, Type, Default, Min, Max, OneOf, Desc string
	Secret                                          bool
	kind                                            string
	value                                           reflect.Value
}

// settings are the settings of c in the order they are declared.
func settings(c *Config) []Setting {
	var out []Setting
	root := reflect.ValueOf(c).Elem()
	for i := range root.NumField() {
		section, name := root.Field(i), root.Type().Field(i).Tag.Get("name")
		for j := range section.NumField() {
			f, tag := section.Field(j), section.Type().Field(j).Tag
			s := Setting{Name: name + "." + tag.Get("name"), Default: tag.Get("default"), Min: tag.Get("min"), Max: tag.Get("max"),
				OneOf: tag.Get("oneof"), Desc: tag.Get("desc"), kind: tag.Get("kind"), value: f}
			s.Env = Prefix + strings.ToUpper(strings.ReplaceAll(s.Name, ".", "_"))
			switch f.Interface().(type) {
			case Secret:
				s.Type, s.Secret = "secret", true
			case time.Duration:
				s.Type = "duration"
			case int:
				s.Type = "number"
			case float64:
				s.Type = "decimal"
			case bool:
				s.Type = "boolean"
			default:
				s.Type = "text"
			}
			out = append(out, s)
		}
	}
	return out
}

// Settings are the declared settings.
func Settings() []Setting { return settings(&Config{}) }

// Defaults is the configuration with nothing set.
func Defaults() *Config {
	c := &Config{}
	for _, s := range settings(c) {
		if s.Default != "" {
			if err := s.set(s.Default); err != nil {
				panic("config: the default of " + s.Name + ": " + err.Error())
			}
		}
	}
	return c
}

// Load reads the settings from environ (NAME=value) and checks them. The error
// names every fault at once and never quotes a secret.
func Load(environ []string) (*Config, error) {
	c := Defaults()
	env := map[string]string{}
	for _, e := range environ {
		if k, v, ok := strings.Cut(e, "="); ok && strings.HasPrefix(k, Prefix) {
			env[k] = v
		}
	}
	var errs []error
	for _, s := range settings(c) {
		if err := s.take(env); err != nil {
			errs = append(errs, err)
		}
	}
	for k := range env {
		errs = append(errs, fmt.Errorf("%s names no setting", k))
	}
	slices.SortFunc(errs, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) })
	errs = append(errs, c.check()...)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// take sets the setting from env, by itself or from the file it names, and
// takes both names out of env. Its error names the setting and no value.
func (s Setting) take(env map[string]string) error {
	v, given := env[s.Env]
	delete(env, s.Env)
	if file, ok := env[s.Env+"_FILE"]; s.Secret && ok {
		delete(env, s.Env+"_FILE")
		raw, err := os.ReadFile(file) // #nosec G304 G703 -- the operator names the file
		switch {
		case given:
			return fmt.Errorf("%s and %s_FILE are both set", s.Env, s.Env)
		case err != nil:
			return fmt.Errorf("%s_FILE cannot be read", s.Env)
		}
		v, given = strings.TrimSpace(string(raw)), true
	}
	if !given {
		return nil
	}
	if err := s.set(v); err != nil {
		return fmt.Errorf("%s: %w", s.Env, err)
	}
	return nil
}

// set reads v into the setting within its bounds.
func (s Setting) set(v string) error {
	switch s.Type {
	case "secret":
		s.value.Set(reflect.ValueOf(NewSecret(v)))
	case "duration":
		return s.setDuration(v)
	case "number":
		n, err := strconv.Atoi(v)
		if err != nil {
			return errors.New("not a whole number")
		}
		lo, _ := strconv.Atoi(s.Min)
		hi, _ := strconv.Atoi(s.Max)
		if n < lo || n > hi {
			return fmt.Errorf("%d is not within %s and %s", n, s.Min, s.Max)
		}
		s.value.SetInt(int64(n))
	case "decimal":
		return s.setDecimal(v)
	case "boolean":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return errors.New("neither true nor false")
		}
		s.value.SetBool(b)
	default:
		return s.setText(v)
	}
	return nil
}

func (s Setting) setDuration(v string) error {
	d, err := time.ParseDuration(v)
	if err != nil {
		return errors.New("not a duration (150ms, 5s, 1h)")
	}
	lo, _ := time.ParseDuration(s.Min)
	hi, _ := time.ParseDuration(s.Max)
	if d < lo || d > hi {
		return fmt.Errorf("%s is not within %s and %s", d, s.Min, s.Max)
	}
	s.value.SetInt(int64(d))
	return nil
}

func (s Setting) setDecimal(v string) error {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return errors.New("not a number")
	}
	lo, _ := strconv.ParseFloat(s.Min, 64)
	hi, _ := strconv.ParseFloat(s.Max, 64)
	if !(f >= lo && f <= hi) { // NaN is within no bounds
		return fmt.Errorf("%v is not within %s and %s", f, s.Min, s.Max)
	}
	s.value.SetFloat(f)
	return nil
}

func (s Setting) setText(v string) error {
	if s.OneOf != "" && !slices.Contains(strings.Fields(s.OneOf), v) {
		return fmt.Errorf("not one of: %s", s.OneOf)
	}
	if s.kind == "url" && v != "" {
		if u, err := url.Parse(v); err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
			return errors.New("not an http or https URL")
		}
	}
	s.value.SetString(v)
	return nil
}

// idleLimit is how long the database lets a transaction idle.
const idleLimit = 10 * time.Second

// check are the faults between settings.
func (c *Config) check() []error {
	var errs []error
	need := func(ok bool, text string) {
		if !ok {
			errs = append(errs, errors.New(text))
		}
	}
	t := c.Translation
	need(c.Server.ListenAddr != c.Server.OpsAddr, "server.ops_addr must differ from server.listen_addr")
	need(c.Server.WriteTimeout > c.Limits.EarlyBudgetMax, "server.write_timeout must be more than limits.early_budget_max")
	need(c.Limits.AnswerBudget <= c.Limits.AnswerBudgetMax, "limits.answer_budget must be at most limits.answer_budget_max")
	need(t.TranslatorURL == "" || c.DB.URL.IsSet(), "translation.translator_url needs db.url: a translation that cannot be stored is never shown")
	need(t.AskTime+t.Timeout < idleLimit, "translation.ask_time and translation.timeout together must be less than 10s")
	need(t.DrainTimeout >= t.Timeout, "translation.drain_timeout must be at least translation.timeout")
	return errs
}

// Show is the effective configuration, one setting a line, secrets hidden.
func (c *Config) Show() string {
	var b strings.Builder
	for _, s := range settings(c) {
		fmt.Fprintf(&b, "%s=%v\n", s.Env, s.value.Interface())
	}
	return b.String()
}

// Docs is the settings' reference (docs/configuration.md).
func Docs() string {
	var b strings.Builder
	b.WriteString("# Configuration\n\nWritten by `viafrei-translator config docs`; do not edit by hand.\n\n" +
		"Every setting is one environment variable. The process refuses to start when a value is outside its bounds or a `" + Prefix + "` variable names no setting, " +
		"and names every fault at once. A secret is never printed; it can be read from the file named by the same variable with `_FILE` added.\n")
	section := ""
	for _, s := range Settings() {
		if name, _, _ := strings.Cut(s.Name, "."); name != section {
			section = name
			b.WriteString("\n## " + section + "\n\n| Variable | Default | Allowed | What it does |\n|---|---|---|---|\n")
		}
		allowed := s.Type
		switch {
		case s.OneOf != "":
			allowed = strings.ReplaceAll(s.OneOf, " ", ", ")
		case s.Min != "":
			allowed = s.Min + " to " + s.Max
		case s.kind != "":
			allowed = s.kind
		}
		def := "none"
		if s.Default != "" {
			def = "`" + s.Default + "`"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", s.Env, def, allowed, s.Desc)
	}
	return b.String()
}
