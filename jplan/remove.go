package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func (s *setup) remove() error {
	settings, err := readSettings(s.settings)
	if err != nil {
		return err
	}
	unhooked, hooksChanged, err := removeMayorHooks(settings.obj)
	if err != nil {
		return err
	}
	config, err := s.configForRemove()
	if err != nil {
		return err
	}
	purged, err := s.purgeTargets()
	if err != nil {
		return err
	}
	exe, err := executablePath()
	if err != nil {
		return fmt.Errorf("locate the running program: %w", err)
	}
	if !s.dry {
		removeStaleBinaries(s.bin)
	}

	if err := s.removeSchedule(); err != nil {
		return err
	}
	if err := s.removeHooks(settings, unhooked, hooksChanged); err != nil {
		return err
	}
	if err := s.removeFiles(exe); err != nil {
		return err
	}
	if err := s.disableConfig(config); err != nil {
		return err
	}
	if err := s.purgeData(purged); err != nil {
		return err
	}
	s.say("")
	s.say(`!! MANUAL STEP, NOT DONE BY THIS COMMAND: the T3 schedule "jmayor: daily" keeps firing until you delete it.`)
	s.say("!! Paste this into any T3 thread:")
	s.say(`!!   List the scheduled tasks and delete every one titled "jmayor: daily".`)
	return nil
}

func (s *setup) configForRemove() (orderedObject, error) {
	data, err := os.ReadFile(s.configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	config, err := parseOrdered(bytes.TrimPrefix(data, utf8BOM))
	if err != nil {
		return nil, fmt.Errorf("%s is not a JSON object (%w); nothing was changed", s.configPath, err)
	}
	return config.with("enabled", false)
}

func (s *setup) removeSchedule() error {
	s.step("Schedule")
	if s.scheduleOff {
		s.say("skipped  scheduled tasks (schedule=off)")
		return nil
	}
	if hostOS != "windows" {
		return nil
	}
	for _, name := range []string{syncTask, dailyTask} {
		if err := s.unregisterTask(name); err != nil {
			return err
		}
	}
	return nil
}

func (s *setup) removeHooks(before settingsFile, after orderedObject, changed bool) error {
	s.step("Hooks in settings.json")
	if before.original == nil {
		return nil
	}
	if !changed {
		s.say("no Mayor hook entries in %s", s.settings)
		return nil
	}
	data, err := after.pretty()
	if err != nil {
		return err
	}
	return s.do("remove the Mayor hook entries from "+s.settings, func() error {
		if err := s.backUpSettings(before, data); err != nil {
			return err
		}
		if err := writeFileAtomic(s.settings, data); err != nil {
			return err
		}
		s.say("removed the Mayor hook entries")
		return nil
	})
}

func (s *setup) removeFiles(exe string) error {
	s.step("Files")
	for _, path := range []string{s.guardFile, s.mayorHome} {
		if err := s.deletePath(path); err != nil {
			return err
		}
	}
	if err := s.removeJmayor(exe); err != nil {
		return err
	}
	if err := s.deletePath(filepath.Join(s.root, "BOARD.md")); err != nil {
		return err
	}
	return s.restoreJplan()
}

func (s *setup) deletePath(path string) error {
	if !pathExists(path) {
		return nil
	}
	return s.do("delete "+path, func() error {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		s.say("deleted  %s", path)
		return nil
	})
}

// A running .exe cannot be deleted on Windows but can be renamed; the next install or remove deletes the .old file.
func (s *setup) removeJmayor(exe string) error {
	if runtime.GOOS != "windows" || !pathExists(s.jmayor) || !samePath(exe, s.jmayor) {
		return s.deletePath(s.jmayor)
	}
	old := s.jmayor + ".old"
	return s.do("rename the running "+s.jmayor+" to "+old, func() error {
		os.Remove(old)
		if err := os.Rename(s.jmayor, old); err != nil {
			return err
		}
		s.say("renamed  %s to %s: the running program cannot delete itself", s.jmayor, old)
		return nil
	})
}

func (s *setup) restoreJplan() error {
	kept := filepath.Join(s.backups, filepath.Base(s.jplan))
	if !pathExists(kept) {
		return nil
	}
	return s.do("restore "+s.jplan+" from "+kept, func() error {
		if err := os.MkdirAll(s.bin, 0o755); err != nil {
			return err
		}
		if err := installFile(kept, s.jplan); err != nil {
			return err
		}
		if err := os.Remove(kept); err != nil {
			return err
		}
		s.say("restored the previous jplan")
		return nil
	})
}

func (s *setup) disableConfig(config orderedObject) error {
	s.step("Config")
	if config == nil {
		return nil
	}
	data, err := config.pretty()
	if err != nil {
		return err
	}
	return s.do("set enabled to false in "+s.configPath, func() error {
		if err := writeFileAtomic(s.configPath, data); err != nil {
			return err
		}
		s.say("enabled is false; data under _mayor stays")
		return nil
	})
}

// Both paths are checked before anything is deleted: a link in the way could otherwise send the recursive delete outside home or root.
func (s *setup) purgeTargets() ([]string, error) {
	if !s.purge {
		return nil, nil
	}
	var found []string
	for _, target := range []struct{ path, within string }{
		{filepath.Join(s.home, "state", "jmayor"), s.home},
		{s.mayorRoot, s.root},
	} {
		if _, err := os.Lstat(target.path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		if err := requireStrictlyInside(target.path, target.within); err != nil {
			return nil, err
		}
		found = append(found, target.path)
	}
	return found, nil
}

func requireStrictlyInside(path, dir string) error {
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	resolved := filepath.Join(resolvedParent, filepath.Base(path))
	rel, err := filepath.Rel(resolvedDir, resolved)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("refusing to purge %s: it resolves to %s, which is not strictly inside %s; nothing was changed", path, resolved, resolvedDir)
	}
	return nil
}

func (s *setup) purgeData(paths []string) error {
	if !s.purge {
		return nil
	}
	s.step("Purge")
	for _, path := range paths {
		if err := s.do("delete "+path, func() error {
			if err := removeTree(path); err != nil {
				return err
			}
			s.say("deleted  %s", path)
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// A link is removed itself; os.RemoveAll is only used on a real directory so it never walks through a link.
func removeTree(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return os.Remove(path)
	}
	return os.RemoveAll(path)
}
