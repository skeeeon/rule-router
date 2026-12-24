package rule

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// unknownKey is how the YAML decoder words a misspelled key.
var unknownKey = regexp.MustCompile(`field (\S+) not found in type \S+`)

// CheckStrict reports mistakes the loader accepts but that make a rule behave
// differently from how it reads: a misspelled key is ignored (`condtions:`
// leaves a rule with no conditions at all), and some condition values can never
// match. The loader stays lenient so that a router already running such a file
// still starts; the tools people write rules with (`rule-cli lint`, `kv push`
// and the web builder) call this as well as the loader.
func CheckStrict(data []byte) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var rules []Rule
	if err := dec.Decode(&rules); err != nil && !errors.Is(err, io.EOF) {
		return errors.New(unknownKey.ReplaceAllString(err.Error(), `unknown key "$1"`))
	}

	for i := range rules {
		r := &rules[i]
		groups := []*Conditions{r.Conditions}
		if r.Action.NATS != nil {
			groups = append(groups, r.Action.NATS.Filter)
		}
		if r.Action.HTTP != nil {
			groups = append(groups, r.Action.HTTP.Filter)
		}
		for _, g := range groups {
			if err := checkConditionValues(g); err != nil {
				return fmt.Errorf("%s: %w", ruleLabel(i, r), err)
			}
		}
	}
	return nil
}

// checkConditionValues finds operators whose value has a type that makes the
// evaluator return the same answer for every message.
func checkConditionValues(c *Conditions) error {
	if c == nil {
		return nil
	}
	for i := range c.Items {
		item := &c.Items[i]
		text, isText := item.Value.(string)
		isVariable := isText && strings.Contains(text, "{")

		switch item.Operator {
		case "recent":
			if isVariable {
				break
			}
			if _, err := time.ParseDuration(text); err != nil {
				return fmt.Errorf("condition on %s: 'recent' needs a duration with a unit, such as \"30s\" or \"5m\", got %v; it never matches otherwise", item.Field, item.Value)
			}
		case "in", "not_in":
			if _, isList := item.Value.([]any); !isList && !isVariable {
				return fmt.Errorf("condition on %s: '%s' needs a list, such as [a, b], got %v", item.Field, item.Operator, item.Value)
			}
		}

		if err := checkConditionValues(item.Conditions); err != nil {
			return err
		}
	}
	for i := range c.Groups {
		if err := checkConditionValues(&c.Groups[i]); err != nil {
			return err
		}
	}
	return nil
}
