package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	syncTask  = "jmayor-sync"
	dailyTask = "jmayor-daily"
)

var (
	hostOS   = runtime.GOOS
	schtasks = runSchtasks
)

func runSchtasks(args ...string) ([]byte, error) {
	return runCommand("", 30*time.Second, "schtasks.exe", args...)
}

type taskTrigger struct {
	start    time.Time
	interval string
	weekdays bool
	disabled bool
}

type taskDefinition struct {
	command   string
	arguments string
	trigger   taskTrigger
	limit     string
}

type taskXML struct {
	XMLName    xml.Name `xml:"http://schemas.microsoft.com/windows/2004/02/mit/task Task"`
	Version    string   `xml:"version,attr"`
	Triggers   taskTriggers
	Principals taskPrincipals
	Settings   taskSettings
	Actions    taskActions
}

type taskTriggers struct {
	Time     *timeTrigger     `xml:"TimeTrigger"`
	Calendar *calendarTrigger `xml:"CalendarTrigger"`
}

type timeTrigger struct {
	Repetition    taskRepetition
	StartBoundary string
	Enabled       bool
}

type taskRepetition struct{ Interval string }

type calendarTrigger struct {
	StartBoundary  string
	Enabled        bool
	ScheduleByWeek weeklySchedule
}

type weeklySchedule struct {
	DaysOfWeek    workdays
	WeeksInterval int
}

type workdays struct{ Monday, Tuesday, Wednesday, Thursday, Friday struct{} }

type taskPrincipals struct{ Principal taskPrincipal }

type taskPrincipal struct {
	ID        string `xml:"id,attr"`
	LogonType string
	RunLevel  string
}

type taskSettings struct {
	MultipleInstancesPolicy    string
	DisallowStartIfOnBatteries bool
	StopIfGoingOnBatteries     bool
	StartWhenAvailable         bool
	ExecutionTimeLimit         string
	Enabled                    bool
}

type taskActions struct {
	Context string `xml:",attr"`
	Exec    taskExec
}

type taskExec struct{ Command, Arguments string }

func (d taskDefinition) document() (string, error) {
	boundary := d.trigger.start.Format("2006-01-02T15:04:05")
	doc := taskXML{
		Version:    "1.2",
		Principals: taskPrincipals{taskPrincipal{ID: "Author", LogonType: "InteractiveToken", RunLevel: "LeastPrivilege"}},
		Settings: taskSettings{
			MultipleInstancesPolicy: "IgnoreNew",
			StartWhenAvailable:      true,
			ExecutionTimeLimit:      d.limit,
			Enabled:                 true,
		},
		Actions: taskActions{Context: "Author", Exec: taskExec{Command: d.command, Arguments: d.arguments}},
	}
	if d.trigger.weekdays {
		doc.Triggers.Calendar = &calendarTrigger{StartBoundary: boundary, Enabled: !d.trigger.disabled, ScheduleByWeek: weeklySchedule{WeeksInterval: 1}}
	} else {
		doc.Triggers.Time = &timeTrigger{Repetition: taskRepetition{Interval: d.trigger.interval}, StartBoundary: boundary, Enabled: !d.trigger.disabled}
	}
	body, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	return `<?xml version="1.0" encoding="UTF-16"?>` + "\n" + string(body) + "\n", nil
}

func utf16LEWithBOM(text string) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, 0, 2+2*len(units))
	out = append(out, 0xFF, 0xFE)
	for _, u := range units {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func createTask(name string, def taskDefinition) error {
	doc, err := def.document()
	if err != nil {
		return err
	}
	file, err := os.CreateTemp("", "jmayor-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(utf16LEWithBOM(doc)); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if _, err := schtasks("/Create", "/TN", name, "/XML", file.Name(), "/F"); err != nil {
		return fmt.Errorf("register scheduled task %s: %w", name, err)
	}
	return nil
}

func deleteTask(name string) error {
	if _, err := schtasks("/Delete", "/TN", name, "/F"); err != nil {
		return fmt.Errorf("delete scheduled task %s: %w", name, err)
	}
	return nil
}

func taskExists(name string) (bool, error) {
	out, err := schtasks("/Query", "/TN", name)
	if err != nil && !taskMissing(out, err) {
		return false, fmt.Errorf("query scheduled task %s: %w", name, err)
	}
	return err == nil, nil
}

// schtasks answers /Query for a task that does not exist with a non-zero exit and "cannot find"; any other failure says nothing about the task.
func taskMissing(out []byte, err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && strings.Contains(strings.ToLower(string(out)+" "+err.Error()), "cannot find")
}

func (s *setup) taskArguments(subcommand string) string {
	return fmt.Sprintf(`--headless "%s" %s`, s.jmayor, subcommand)
}

func (s *setup) syncTaskDefinition() taskDefinition {
	return taskDefinition{command: "conhost.exe", arguments: s.taskArguments("sync"), trigger: taskTrigger{start: now(), interval: "PT10M"}, limit: "PT5M"}
}

func (s *setup) dailyTaskDefinition() taskDefinition {
	at := now()
	hour, minute := hourMinute(s.dailyTime)
	start := time.Date(at.Year(), at.Month(), at.Day(), hour, minute, 0, 0, at.Location())
	return taskDefinition{command: "conhost.exe", arguments: s.taskArguments("mayor run daily"), trigger: taskTrigger{start: start, weekdays: true}, limit: "PT20M"}
}

func (s *setup) scheduleTasks(runner string) error {
	s.step("Schedule (runner " + runner + ")")
	if s.scheduleOff {
		s.say("skipped  scheduled tasks (schedule=off)")
		return nil
	}
	if hostOS != "windows" {
		s.say("add to your crontab:")
		for _, line := range cronLines(runner, s.dailyTime) {
			s.say("%s", line)
		}
		return nil
	}
	if err := s.registerTask(syncTask, s.syncTaskDefinition(), "every 10 minutes"); err != nil {
		return err
	}
	if runner == "claude" {
		return s.registerTask(dailyTask, s.dailyTaskDefinition(), "Monday to Friday "+s.dailyTime)
	}
	return s.unregisterTask(dailyTask)
}

// The time was validated against dailyTimeForm when the arguments were read.
func hourMinute(hhmm string) (hour, minute int) {
	hour, _ = strconv.Atoi(hhmm[:2])
	minute, _ = strconv.Atoi(hhmm[3:])
	return hour, minute
}

func cronLines(runner, dailyTime string) []string {
	lines := []string{"*/10 * * * * $HOME/.claude/bin/jmayor sync"}
	if runner == "claude" {
		hour, minute := hourMinute(dailyTime)
		lines = append(lines, fmt.Sprintf("%d %d * * 1-5 $HOME/.claude/bin/jmayor mayor run daily", minute, hour))
	}
	return lines
}

func (s *setup) registerTask(name string, def taskDefinition, schedule string) error {
	s.say("task %s runs: %s %s", name, def.command, def.arguments)
	s.say("task %s schedule: %s", name, schedule)
	return s.do("register scheduled task "+name, func() error {
		if err := createTask(name, def); err != nil {
			return err
		}
		s.say("registered %s (%s)", name, schedule)
		return nil
	})
}

func (s *setup) unregisterTask(name string) error {
	return s.do("unregister scheduled task "+name+" if it exists", func() error {
		exists, err := taskExists(name)
		if err != nil || !exists {
			return err
		}
		if err := deleteTask(name); err != nil {
			return err
		}
		s.say("unregistered %s", name)
		return nil
	})
}
