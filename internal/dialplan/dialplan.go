// SPDX-License-Identifier: Apache-2.0

// Package dialplan reads the switch's static dialplan tree for the read-only
// SIP screen. It is deliberately a parser, not an evaluator of Lua: what a
// script decides is reported as dynamic, never guessed from its name.
package dialplan

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ErrUnavailable means no dialplan tree was mounted, or the configured path
// is not a directory. The screen says so instead of showing an empty plan.
var ErrUnavailable = errors.New("dialplan directory is not available")

// Condition is one <condition> element.
type Condition struct {
	Field      string `json:"field"`
	Expression string `json:"expression"`
	Break      string `json:"break,omitempty"`
}

// Action is one <action> element.
type Action struct {
	Application string `json:"application"`
	Data        string `json:"data"`
}

// Rule is one <extension>.
type Rule struct {
	ID         string      `json:"id"`
	File       string      `json:"file"`
	Name       string      `json:"name"`
	Conditions []Condition `json:"conditions"`
	Actions    []Action    `json:"actions"`
	// TargetKind and Target are derived from the actions, not authored.
	TargetKind string `json:"targetKind"`
	Target     string `json:"target,omitempty"`
	// IsDynamic marks a rule whose Lua condition cannot be evaluated here.
	IsDynamic bool `json:"isDynamic"`
}

// Context is one <context>.
type Context struct {
	Name  string `json:"name"`
	Rules []Rule `json:"rules"`
}

// Document is the whole static tree.
type Document struct {
	Source   string    `json:"source"`
	Files    []string  `json:"files"`
	Contexts []Context `json:"contexts"`
	Warnings []string  `json:"warnings"`
}

// Load reads every .xml file under dir. Include order follows the directory
// walk: aicc.xml before aicc/*, public.xml before public/*, which is how the
// switch's own X-PRE-PROCESS includes append the deployment's files.
func Load(dir string) (Document, error) {
	return LoadDirs(dir)
}

// LoadDirs reads several roots in order. The base tree and the deployment's
// aicc/*.xml are mounted separately (a nested read-only mount cannot create
// its own mountpoint), and their contexts are merged into one document.
func LoadDirs(dirs ...string) (Document, error) {
	var merged Document
	var firstErr error
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if merged.Source != "" {
			merged.Source += ","
		}
		merged.Source += dir
		doc, err := loadDir(dir)
		if err != nil && !errors.Is(err, ErrUnavailable) && firstErr == nil {
			firstErr = err
		}
		merged.Files = append(merged.Files, doc.Files...)
		merged.Warnings = append(merged.Warnings, doc.Warnings...)
		for _, context := range doc.Contexts {
			found := false
			for i := range merged.Contexts {
				if merged.Contexts[i].Name == context.Name {
					merged.Contexts[i].Rules = append(merged.Contexts[i].Rules, context.Rules...)
					found = true
					break
				}
			}
			if !found {
				merged.Contexts = append(merged.Contexts, context)
			}
		}
	}
	if len(merged.Contexts) == 0 {
		if firstErr != nil {
			return merged, firstErr
		}
		return merged, ErrUnavailable
	}
	return merged, nil
}

func loadDir(dir string) (Document, error) {
	if strings.TrimSpace(dir) == "" {
		return Document{Source: dir}, ErrUnavailable
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return Document{Source: dir}, ErrUnavailable
	}

	var files []string
	err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".xml") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return Document{Source: dir}, fmt.Errorf("walk dialplan: %w", err)
	}
	sort.Strings(files)

	doc := Document{Source: dir}
	byName := make(map[string]int)
	for _, path := range files {
		rel, _ := filepath.Rel(dir, path)
		// Default and demo contexts are not part of aicc/public routing and
		// would bury the two contexts this screen is about.
		if strings.HasPrefix(rel, "default"+string(filepath.Separator)) ||
			strings.HasPrefix(rel, "skinny-patterns"+string(filepath.Separator)) ||
			rel == "default.xml" || rel == "skinny-patterns.xml" {
			continue
		}
		if err := parseFile(path, rel, &doc, byName); err != nil {
			doc.Warnings = append(doc.Warnings, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		doc.Files = append(doc.Files, rel)
	}
	if len(doc.Contexts) == 0 {
		return doc, ErrUnavailable
	}
	return doc, nil
}

// parseFile adds the contexts in one XML file. It accepts both the bare
// <context> form of aicc.xml/public.xml and the <include><context> form the
// deployment's aicc/*.xml files use.
func parseFile(path, rel string, doc *Document, byName map[string]int) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var parsed fileXML
	if err := xml.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	contexts := append([]contextXML{}, parsed.Contexts...)
	for _, include := range parsed.Includes {
		contexts = append(contexts, include.Contexts...)
	}
	for _, c := range contexts {
		addRules(doc, byName, strings.TrimSpace(c.Name), rel, c.Extensions)
	}
	// public/*.xml and aicc/*.xml are include fragments: their <extension>
	// elements have no <context> wrapper because the file they are included
	// into supplies it. The directory names that context.
	if len(parsed.Extensions) > 0 {
		addRules(doc, byName, contextForPath(rel), rel, parsed.Extensions)
	}
	return nil
}

func addRules(doc *Document, byName map[string]int, name, rel string, extensions []extensionXML) {
	if name == "" {
		return
	}
	idx, ok := byName[name]
	if !ok {
		idx = len(doc.Contexts)
		byName[name] = idx
		doc.Contexts = append(doc.Contexts, Context{Name: name})
	}
	for i, ext := range extensions {
		rule := Rule{
			ID:   fmt.Sprintf("%s#%d", rel, i),
			File: rel,
			Name: strings.TrimSpace(ext.Name),
		}
		for _, cond := range ext.Conditions {
			rule.Conditions = append(rule.Conditions, Condition{
				Field: strings.TrimSpace(cond.Field), Expression: cond.Expression, Break: cond.Break,
			})
			for _, action := range cond.Actions {
				rule.Actions = append(rule.Actions, Action{
					Application: strings.TrimSpace(action.Application), Data: action.Data,
				})
			}
			if strings.Contains(strings.ToLower(cond.Field), "lua(") {
				rule.IsDynamic = true
			}
		}
		rule.TargetKind, rule.Target = classify(rule.Actions)
		doc.Contexts[idx].Rules = append(doc.Contexts[idx].Rules, rule)
	}
}

func contextForPath(rel string) string {
	first := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
	if first == "public" || first == "aicc" {
		return first
	}
	return ""
}

type fileXML struct {
	Contexts   []contextXML   `xml:"context"`
	Extensions []extensionXML `xml:"extension"`
	Includes   []struct {
		Contexts   []contextXML   `xml:"context"`
		Extensions []extensionXML `xml:"extension"`
	} `xml:"include"`
}

type contextXML struct {
	Name       string         `xml:"name,attr"`
	Extensions []extensionXML `xml:"extension"`
}

type extensionXML struct {
	Name       string         `xml:"name,attr"`
	Conditions []conditionXML `xml:"condition"`
}

type conditionXML struct {
	Field      string      `xml:"field,attr"`
	Expression string      `xml:"expression,attr"`
	Break      string      `xml:"break,attr"`
	Actions    []actionXML `xml:"action"`
}

type actionXML struct {
	Application string `xml:"application,attr"`
	Data        string `xml:"data,attr"`
}

// classify names the strongest thing a rule sends a call to. A rule often
// runs several actions before the bridge (exports, tracking, timeout); the
// bridge/transfer is what the call reaches.
func classify(actions []Action) (kind, target string) {
	best := 0
	set := func(priority int, k, t string) {
		if priority > best {
			best, kind, target = priority, k, t
		}
	}
	for _, action := range actions {
		data := strings.TrimSpace(action.Data)
		switch action.Application {
		case "bridge":
			if m := regexp.MustCompile(`sofia/gateway/([^/]+)/`).FindStringSubmatch(data); m != nil {
				set(5, "GATEWAY", m[1])
			} else if m := regexp.MustCompile(`user/([^@;/\s]+)`).FindStringSubmatch(data); m != nil {
				set(5, "USER", m[1])
			} else if strings.Contains(data, "loopback/") {
				set(5, "LOOPBACK", "")
			} else {
				set(5, "SIP", "")
			}
		case "transfer":
			parts := strings.Fields(data)
			if len(parts) >= 3 {
				set(4, "PUBLIC", parts[len(parts)-1])
			} else {
				set(4, "TRANSFER", data)
			}
		case "callcenter":
			if parts := strings.Fields(data); len(parts) > 0 {
				set(3, "QUEUE", parts[0])
			} else {
				set(3, "QUEUE", "")
			}
		case "lua":
			if parts := strings.Fields(data); len(parts) > 0 {
				set(2, "LUA", parts[0])
			} else {
				set(2, "LUA", "")
			}
		}
	}
	if kind == "" {
		return "NONE", ""
	}
	return kind, target
}

// MatchStep is one context's rule that the number reached.
type MatchStep struct {
	Context     string   `json:"context"`
	RuleName    string   `json:"ruleName"`
	File        string   `json:"file"`
	Captures    []string `json:"captures,omitempty"`
	TargetKind  string   `json:"targetKind"`
	Target      string   `json:"target,omitempty"`
	NextContext string   `json:"nextContext,omitempty"`
	Note        string   `json:"note,omitempty"`
}

// MatchResult is the route a number takes.
type MatchResult struct {
	Number     string      `json:"number"`
	Matched    bool        `json:"matched"`
	Steps      []MatchStep `json:"steps"`
	TargetKind string      `json:"targetKind"`
	Target     string      `json:"target,omitempty"`
	Note       string      `json:"note,omitempty"`
}

// Match evaluates number in start ("aicc" or "public"). When follow is true,
// a transfer to another context continues there. knownDIDs answers the one
// Lua condition whose input is the platform's own numbers; nil means "not
// known", which makes that condition fail rather than guess.
func Match(doc Document, start, number string, follow bool, knownDIDs map[string]bool) MatchResult {
	result := MatchResult{Number: number, TargetKind: "NONE", Steps: []MatchStep{}}
	context := normalizeContext(start)
	seen := map[string]bool{}
	for context != "" && !seen[context] {
		seen[context] = true
		rules, ok := rulesFor(doc, context)
		if !ok {
			result.Note = fmt.Sprintf("context %q is not in the dialplan", context)
			break
		}
		step, ok := matchContext(rules, context, number, knownDIDs)
		if !ok {
			if len(result.Steps) == 0 {
				result.Note = "no rule matched in context " + context
			}
			break
		}
		result.Steps = append(result.Steps, step)
		result.Matched = true
		result.TargetKind, result.Target = step.TargetKind, step.Target
		next := step.NextContext
		if !follow || next == "" || next == context {
			if next == context {
				result.Note = "transfer to the same context"
			}
			break
		}
		context = next
	}
	return result
}

func rulesFor(doc Document, name string) ([]Rule, bool) {
	for _, c := range doc.Contexts {
		if strings.EqualFold(c.Name, name) {
			return c.Rules, true
		}
	}
	return nil, false
}

func normalizeContext(context string) string {
	switch strings.ToUpper(strings.TrimSpace(context)) {
	case "PUBLIC":
		return "public"
	default:
		return "aicc"
	}
}

func matchContext(rules []Rule, context, number string, knownDIDs map[string]bool) (MatchStep, bool) {
	for _, rule := range rules {
		captures, ok, dynamic := matchRule(rule, number, knownDIDs)
		if !ok {
			continue
		}
		step := MatchStep{
			Context: context, RuleName: rule.Name, File: rule.File,
			Captures: captures, TargetKind: rule.TargetKind, Target: expandTarget(rule.Target, captures),
			NextContext: nextContext(rule),
			Note:        dynamicNote(rule, dynamic),
		}
		return step, true
	}
	return MatchStep{}, false
}

func matchRule(rule Rule, number string, knownDIDs map[string]bool) ([]string, bool, bool) {
	var captures []string
	matchedDestination := false
	dynamic := false
	for _, condition := range rule.Conditions {
		field := strings.TrimSpace(condition.Field)
		if field == "destination_number" {
			re, err := regexp.Compile(condition.Expression)
			if err != nil {
				continue
			}
			m := re.FindStringSubmatch(number)
			if m == nil {
				return nil, false, false
			}
			matchedDestination = true
			captures = append([]string{}, m...)
			continue
		}
		if strings.Contains(strings.ToLower(field), "lua(aicc_did_route.lua") {
			if knownDIDs == nil || !knownDIDs[number] {
				return nil, false, true
			}
			continue
		}
		// Other conditions are call state, not destination: they are not
		// evaluated from a number alone. Say so instead of pretending.
		dynamic = true
	}
	return captures, matchedDestination, dynamic
}

func nextContext(rule Rule) string {
	for _, action := range rule.Actions {
		if action.Application != "transfer" {
			continue
		}
		parts := strings.Fields(action.Data)
		if len(parts) >= 3 && strings.EqualFold(parts[len(parts)-2], "XML") {
			return parts[len(parts)-1]
		}
	}
	return ""
}

func dynamicNote(rule Rule, dynamic bool) string {
	if rule.IsDynamic || dynamic {
		return "some conditions are decided by Lua or call state and are not evaluated here"
	}
	return ""
}

// NumberMatch is a small helper for tests and callers that only need the
// first result.
func NumberMatch(doc Document, context, number string, knownDIDs map[string]bool) MatchResult {
	return Match(doc, context, number, true, knownDIDs)
}

// expandTarget fills the regex captures a dial string carries ($1, $2) so the
// screen shows the endpoint the rule reaches, not the placeholder.
func expandTarget(target string, captures []string) string {
	for i := len(captures) - 1; i >= 1; i-- {
		target = strings.ReplaceAll(target, "$"+strconv.Itoa(i), captures[i])
	}
	return target
}
