package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	mineWindow  = 3
	mineTop     = 15
	mineExample = 160
)

type toolCall struct {
	tool, input, result string
	answered, failed    bool
}

type recovery struct {
	key                  string
	count                int
	fail, error, success string
}

// cmdMine is read-only: it lists the tool calls that failed and then worked within the next few calls of the same tool.
func cmdMine(root string, kv map[string]string, out io.Writer) error {
	days := 7
	if v := kv["days"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fmt.Errorf("days=%q is not a positive number", v)
		}
		days = n
	}
	groups, files := mineTranscripts(days)
	fmt.Fprintf(out, "%d transcripts from the last %d days; a failed tool call followed by a success of the same tool within %d calls\n", files, days, mineWindow)
	for i, g := range groups {
		if i == mineTop {
			break
		}
		fmt.Fprintf(out, "\n%d  %s\n  fail:  %s\n  error: %s\n  then:  %s\n", g.count, g.key, g.fail, g.error, g.success)
	}
	return nil
}

func mineTranscripts(days int) ([]recovery, int) {
	paths, _ := filepath.Glob(filepath.Join(claudeDir(), "projects", "*", "*.jsonl"))
	cutoff := now().Add(-time.Duration(days) * 24 * time.Hour)
	byKey := map[string]*recovery{}
	files := 0
	for _, path := range paths {
		if info, err := os.Stat(path); err != nil || info.ModTime().Before(cutoff) {
			continue
		}
		files++
		calls := readToolCalls(path)
		for i, c := range calls {
			if !c.failed {
				continue
			}
			seen := 0
			for _, next := range calls[i+1:] {
				if next.tool != c.tool {
					continue
				}
				if next.answered && !next.failed {
					key := mineKey(c)
					g := byKey[key]
					if g == nil {
						g = &recovery{key: key, fail: example(c.input), error: example(c.result), success: example(next.input)}
						byKey[key] = g
					}
					g.count++
					break
				}
				if seen++; seen == mineWindow {
					break
				}
			}
		}
	}
	var groups []recovery
	for _, g := range byKey {
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].count != groups[j].count {
			return groups[i].count > groups[j].count
		}
		return groups[i].key < groups[j].key
	})
	return groups, files
}

func example(s string) string { return clip(oneLine(s), mineExample) }

func mineKey(c toolCall) string {
	if c.tool == "Bash" || c.tool == "PowerShell" {
		if fields := strings.Fields(c.input); len(fields) > 0 {
			return c.tool + " " + fields[0]
		}
	}
	return c.tool
}

func readToolCalls(path string) []toolCall {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var calls []toolCall
	byID := map[string]int{}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if bytes.Contains(line, []byte(`"tool_use`)) || bytes.Contains(line, []byte(`"tool_result"`)) {
			var rec struct {
				Message struct {
					Content json.RawMessage `json:"content"`
				} `json:"message"`
			}
			var blocks []struct {
				Type      string          `json:"type"`
				ID        string          `json:"id"`
				Name      string          `json:"name"`
				Input     json.RawMessage `json:"input"`
				ToolUseID string          `json:"tool_use_id"`
				IsError   bool            `json:"is_error"`
				Content   json.RawMessage `json:"content"`
			}
			if json.Unmarshal(line, &rec) == nil && json.Unmarshal(rec.Message.Content, &blocks) == nil {
				for _, b := range blocks {
					switch b.Type {
					case "tool_use":
						byID[b.ID] = len(calls)
						calls = append(calls, toolCall{tool: b.Name, input: callInput(b.Input)})
					case "tool_result":
						if i, ok := byID[b.ToolUseID]; ok {
							calls[i].answered, calls[i].failed, calls[i].result = true, b.IsError, resultText(b.Content)
						}
					}
				}
			}
		}
		if err != nil {
			return calls
		}
	}
}

func callInput(raw json.RawMessage) string {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &in) == nil && in.Command != "" {
		return in.Command
	}
	return string(raw)
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &parts)
	var texts []string
	for _, p := range parts {
		texts = append(texts, p.Text)
	}
	return strings.Join(texts, " ")
}
