package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

var (
	utf8BOM          = []byte{0xEF, 0xBB, 0xBF}
	hookEvents       = []string{"SessionStart", "Stop"}
	mayorHookCommand = regexp.MustCompile(`(jmayor(\.exe)?|jplan") hook$`)
)

type member struct {
	key   string
	value json.RawMessage
}

// orderedObject keeps the key order of the file it was read from; a map would sort the keys on write.
type orderedObject []member

func parseOrdered(data []byte) (orderedObject, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil {
		return nil, syntaxError(err)
	}
	if token != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	obj := orderedObject{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, syntaxError(err)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, syntaxError(err)
		}
		obj = append(obj, member{key: key.(string), value: value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, syntaxError(err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the JSON object")
	}
	return obj, nil
}

func syntaxError(err error) error {
	if errors.Is(err, io.EOF) {
		return errors.New("unexpected end of input")
	}
	return err
}

func (o orderedObject) get(key string) (json.RawMessage, bool) {
	for _, m := range o {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

// with replaces the value in place, or appends the key when it is new.
func (o orderedObject) with(key string, value any) (orderedObject, error) {
	raw, err := marshalJSON(value)
	if err != nil {
		return nil, err
	}
	out := append(orderedObject(nil), o...)
	for i := range out {
		if out[i].key == key {
			out[i].value = raw
			return out, nil
		}
	}
	return append(out, member{key: key, value: raw}), nil
}

func (o orderedObject) without(key string) orderedObject {
	var out orderedObject
	for _, m := range o {
		if m.key != key {
			out = append(out, m)
		}
	}
	return out
}

func (o orderedObject) compact() (json.RawMessage, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		key, err := marshalJSON(m.key)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func (o orderedObject) pretty() ([]byte, error) {
	compact, err := o.compact()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// Hooks and commands carry characters like & and <, so HTML escaping would change what the owner wrote.
func marshalJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

func marshalIndent(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

type hookSpec struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

type hookEntry struct {
	Matcher string     `json:"matcher,omitempty"`
	Hooks   []hookSpec `json:"hooks"`
}

func isMayorEntry(raw json.RawMessage) bool {
	var entry struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(raw, &entry) != nil {
		return false
	}
	for _, h := range entry.Hooks {
		if mayorHookCommand.MatchString(h.Command) {
			return true
		}
	}
	return false
}

func withoutMayorEntries(entries []json.RawMessage) []json.RawMessage {
	var kept []json.RawMessage
	for _, e := range entries {
		if !isMayorEntry(e) {
			kept = append(kept, e)
		}
	}
	return kept
}

// addMayorHooks drops any earlier Mayor entry and appends a fresh one, so a re-install never doubles up.
func addMayorHooks(settings orderedObject, command string) (orderedObject, error) {
	return editHooks(settings, func(event string, entries []json.RawMessage) ([]json.RawMessage, error) {
		entry := hookEntry{Hooks: []hookSpec{{Type: "command", Command: command}}}
		if event == "SessionStart" {
			entry.Matcher = "startup|resume"
		}
		raw, err := marshalJSON(entry)
		if err != nil {
			return nil, err
		}
		return append(withoutMayorEntries(entries), raw), nil
	})
}

// removeMayorHooks reports whether it removed anything, so a settings file without Mayor entries is left as the owner wrote it.
func removeMayorHooks(settings orderedObject) (orderedObject, bool, error) {
	changed := false
	edited, err := editHooks(settings, func(_ string, entries []json.RawMessage) ([]json.RawMessage, error) {
		kept := withoutMayorEntries(entries)
		changed = changed || len(kept) != len(entries)
		return kept, nil
	})
	return edited, changed, err
}

// editHooks touches only the SessionStart and Stop arrays inside hooks; every other member keeps its place and bytes.
func editHooks(settings orderedObject, edit func(event string, entries []json.RawMessage) ([]json.RawMessage, error)) (orderedObject, error) {
	hooks := orderedObject{}
	if raw, ok := settings.get("hooks"); ok {
		var err error
		if hooks, err = parseOrdered(raw); err != nil {
			return nil, fmt.Errorf("hooks: %w", err)
		}
	}
	for _, event := range hookEvents {
		var entries []json.RawMessage
		if raw, ok := hooks.get(event); ok {
			if err := json.Unmarshal(raw, &entries); err != nil {
				return nil, fmt.Errorf("hooks.%s is not an array: %w", event, err)
			}
		}
		edited, err := edit(event, entries)
		if err != nil {
			return nil, err
		}
		if len(edited) == 0 {
			hooks = hooks.without(event)
			continue
		}
		if hooks, err = hooks.with(event, edited); err != nil {
			return nil, err
		}
	}
	if len(hooks) == 0 {
		return settings.without("hooks"), nil
	}
	compact, err := hooks.compact()
	if err != nil {
		return nil, err
	}
	return settings.with("hooks", compact)
}
