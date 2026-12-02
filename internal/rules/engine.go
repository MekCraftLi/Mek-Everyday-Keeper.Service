package rules

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"gopkg.in/yaml.v3"
)

type Rule struct {
	Name             string   `yaml:"name" json:"name"`
	Process          string   `yaml:"process,omitempty" json:"process,omitempty"`
	Domain           string   `yaml:"domain,omitempty" json:"domain,omitempty"`
	DocumentContains string   `yaml:"document_contains,omitempty" json:"document_contains,omitempty"`
	TitleRegex       string   `yaml:"title_regex,omitempty" json:"title_regex,omitempty"`
	InMeeting        *bool    `yaml:"in_meeting,omitempty" json:"in_meeting,omitempty"`
	Project          string   `yaml:"project,omitempty" json:"project,omitempty"`
	Tags             []string `yaml:"tags" json:"tags"`

	compiledTitle *regexp.Regexp
}

type RuleSet struct {
	Rules []Rule `yaml:"rules" json:"rules"`
}

type Engine struct {
	rules []Rule
}

func NewEngine(rules []Rule) (*Engine, error) {
	compiled := make([]Rule, len(rules))
	for i, r := range rules {
		if r.TitleRegex != "" {
			re, err := regexp.Compile(r.TitleRegex)
			if err != nil {
				return nil, fmt.Errorf("rule %q invalid title_regex: %w", r.Name, err)
			}
			r.compiledTitle = re
		}
		compiled[i] = r
	}
	return &Engine{rules: compiled}, nil
}

func LoadFile(path string) (*Engine, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rs RuleSet
	if err := yaml.Unmarshal(raw, &rs); err != nil {
		return nil, err
	}
	return NewEngine(rs.Rules)
}

func (e *Engine) Evaluate(ev model.WindowEvent) []string {
	if e == nil || len(e.rules) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var tags []string
	add := func(t string) {
		if t == "" {
			return
		}
		if _, ok := seen[t]; !ok {
			seen[t] = struct{}{}
			tags = append(tags, t)
		}
	}

	for _, r := range e.rules {
		if !matches(r, ev) {
			continue
		}
		if r.Project != "" {
			add("project:" + r.Project)
		}
		for _, t := range r.Tags {
			add(t)
		}
	}
	return tags
}

func matches(r Rule, ev model.WindowEvent) bool {
	if r.Process != "" && !strings.EqualFold(r.Process, ev.ProcessName) {
		return false
	}
	if r.Domain != "" && !strings.EqualFold(r.Domain, ev.Domain) {
		return false
	}
	if r.DocumentContains != "" && !strings.Contains(strings.ToLower(ev.Document), strings.ToLower(r.DocumentContains)) {
		return false
	}
	if r.compiledTitle != nil && !r.compiledTitle.MatchString(ev.WindowTitle) {
		return false
	}
	if r.InMeeting != nil && ev.InMeeting != *r.InMeeting {
		return false
	}
	return true
}
