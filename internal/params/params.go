// Package params ties a feature's adjustable settings (colours, physical
// properties, numbers, switches…) to the exact value in the code, so the user
// can change them from the block without asking the AI to write code.
//
// A parameter is found by a line template: the code line with the value
// replaced by {{value}}, e.g. `export const gravity = {{value}};`. The
// template must match exactly one line of its file.
package params

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Kinds of parameters.
const (
	Color   = "color"   // #rgb, #rrggbb or #rrggbbaa
	Number  = "number"  // a decimal number
	Integer = "integer" // a whole number
	Boolean = "boolean" // true / false (in the code's own spelling)
	Choice  = "choice"  // one of Options
	Text    = "text"    // a short text without quotes or line breaks
)

// Kinds lists the kinds for forms.
var Kinds = []string{Color, Number, Integer, Boolean, Choice, Text}

// Placeholder marks the value in a template.
const Placeholder = "{{value}}"

// Spec is how a parameter is found and what values it accepts.
type Spec struct {
	Kind     string   `json:"kind"`
	Path     string   `json:"path"`     // file, relative to the project
	Template string   `json:"template"` // the code line with {{value}}
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Options  []string `json:"options,omitempty"`
}

// ErrNotFound means the template matches no line (the code changed).
var ErrNotFound = errors.New("程式碼裡找不到這個參數（那一行可能被改掉了）")

// TemplateFrom makes a template from a code line and the value in it.
func TemplateFrom(line, value string) (string, error) {
	line = strings.TrimRight(line, "\r\n")
	if value == "" || strings.Count(line, value) != 1 {
		return "", fmt.Errorf("那一行裡要剛好出現一次「%s」", value)
	}
	return strings.TrimSpace(strings.Replace(line, value, Placeholder, 1)), nil
}

// pattern compiles a template into a line regexp with the value as group 2.
func pattern(template string) (*regexp.Regexp, error) {
	template = strings.TrimSpace(template)
	if strings.Count(template, Placeholder) != 1 {
		return nil, errors.New("模板裡要剛好有一個 {{value}}")
	}
	before, after, _ := strings.Cut(template, Placeholder)
	return regexp.Compile(`(?m)^([ \t]*)` + regexp.QuoteMeta(before) + `(.+?)` + regexp.QuoteMeta(after) + `[ \t]*\r?$`)
}

func file(root, path string) (string, error) {
	full := filepath.Join(root, filepath.FromSlash(path))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s 不在專案資料夾裡", path)
	}
	return full, nil
}

// Read returns the value in the code now.
func Read(root string, s Spec) (string, error) {
	re, err := pattern(s.Template)
	if err != nil {
		return "", err
	}
	full, err := file(root, s.Path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	m := re.FindAllStringSubmatch(string(data), -1)
	switch {
	case len(m) == 0:
		return "", ErrNotFound
	case len(m) > 1:
		return "", fmt.Errorf("程式碼裡有 %d 行都符合這個參數，無法確定是哪一個", len(m))
	}
	return m[0][2], nil
}

// Write puts a value in the code and returns the file before and after.
func Write(root string, s Spec, value string) (before, after string, err error) {
	re, err := pattern(s.Template)
	if err != nil {
		return "", "", err
	}
	full, err := file(root, s.Path)
	if err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", "", err
	}
	before = string(data)
	locs := re.FindAllStringSubmatchIndex(before, -1)
	switch {
	case len(locs) == 0:
		return "", "", ErrNotFound
	case len(locs) > 1:
		return "", "", fmt.Errorf("程式碼裡有 %d 行都符合這個參數，無法確定是哪一個", len(locs))
	}
	start, end := locs[0][4], locs[0][5] // group 2: the value
	after = before[:start] + value + before[end:]
	if err := os.WriteFile(full, []byte(after), 0o644); err != nil {
		return "", "", err
	}
	return before, after, nil
}

var (
	hexColor = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	booleans = map[string]string{"true": "false", "false": "true", "True": "False", "False": "True", "TRUE": "FALSE", "FALSE": "TRUE"}
)

// Check validates a new value and returns it as it will be written. current
// is the value in the code now (it decides how a boolean is spelled).
func Check(s Spec, value, current string) (string, error) {
	value = strings.TrimSpace(value)
	switch s.Kind {
	case Color:
		if !hexColor.MatchString(value) {
			return "", errors.New("顏色要寫成 #rrggbb")
		}
		return value, nil
	case Number, Integer:
		f, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return "", errors.New("要填數字")
		}
		if s.Kind == Integer && f != math.Trunc(f) {
			return "", errors.New("要填整數")
		}
		if s.Min != nil && f < *s.Min {
			return "", fmt.Errorf("不能小於 %v", *s.Min)
		}
		if s.Max != nil && f > *s.Max {
			return "", fmt.Errorf("不能大於 %v", *s.Max)
		}
		return value, nil
	case Boolean:
		on := strings.EqualFold(value, "true")
		if !on && !strings.EqualFold(value, "false") {
			return "", errors.New("要填 true 或 false")
		}
		// Keep the code's own spelling (true / True / TRUE).
		if _, ok := booleans[current]; ok {
			isTrue := strings.EqualFold(current, "true")
			if on == isTrue {
				return current, nil
			}
			return booleans[current], nil
		}
		return strings.ToLower(value), nil
	case Choice:
		for _, o := range s.Options {
			if o == value {
				return value, nil
			}
		}
		return "", fmt.Errorf("只能是：%s", strings.Join(s.Options, "、"))
	case Text:
		if strings.ContainsAny(value, "\"'`\r\n\\") {
			return "", errors.New("文字不能有引號、反斜線或換行")
		}
		return value, nil
	}
	return "", fmt.Errorf("不認得的參數類型 %q", s.Kind)
}
