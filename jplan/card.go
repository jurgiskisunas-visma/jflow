package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

var stageName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}$`)

// cmdCard is a hook entry point: after a compaction it puts the task's ledger line, state and stage card back into context.
// It never blocks a session, so every unexpected input ends in silence and exit 0.
func cmdCard(root string, in io.Reader, out io.Writer) error {
	var ev struct {
		Event      string `json:"hook_event_name"`
		Source     string `json:"source"`
		Transcript string `json:"transcript_path"`
	}
	data, _ := io.ReadAll(io.LimitReader(in, 1<<20))
	if json.Unmarshal(bytes.TrimPrefix(data, utf8BOM), &ev) != nil || ev.Event != "SessionStart" || ev.Source != "compact" || ev.Transcript == "" {
		return nil
	}
	key := lastLedgerKey(ev.Transcript)
	if key == "" {
		return nil
	}
	t, err := find(root, key)
	if err != nil {
		return nil
	}
	text := "Ledger: " + taskKey(t) + " - " + t.dir + "\nStatus: " + t.s("status") + "\nNext: " + t.s("next") + "\nStage: " + t.s("stage") + "\n"
	if stage := t.s("stage"); stageName.MatchString(stage) {
		if card, err := os.ReadFile(filepath.Join(claudeDir(), "skills", "jflow", "cards", stage+".md")); err == nil {
			text += "\n" + string(card)
		}
	}
	json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "SessionStart", "additionalContext": text}})
	return nil
}

func lastLedgerKey(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	key := ""
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if all := ledgerLine.FindAllSubmatch(line, -1); len(all) > 0 {
			m := all[len(all)-1]
			key = string(m[1]) + "/" + string(m[2])
		}
		if err != nil {
			return key
		}
	}
}
