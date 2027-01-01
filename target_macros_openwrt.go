//go:build jetkvm_openwrt

package kvm

import (
	"bytes"
	"encoding/json"
	"errors"

	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/uuid"
)

// Separate from appliance JSON, so upgrades do not rewrite the stock macro
// template or break an r10 rollback. New slots start empty.
type targetMacroData struct {
	Version      int                        `json:"version"`
	Installation string                     `json:"installationId"`
	Targets      map[string][]KeyboardMacro `json:"targets"`
}
type targetMacroStore struct {
	sync.Mutex
	path    string
	pending bool
	data    targetMacroData
}

var scopedMacros targetMacroStore

const macroFileMax = 2 << 20

func cloneTargetMacros(m []KeyboardMacro) []KeyboardMacro {
	r := make([]KeyboardMacro, len(m))
	for i, macro := range m {
		r[i] = macro
		r[i].Steps = make([]KeyboardMacroStep, len(macro.Steps))
		for j, st := range macro.Steps {
			r[i].Steps[j] = st
			r[i].Steps[j].Keys = append([]string{}, st.Keys...)
			r[i].Steps[j].Modifiers = append([]string{}, st.Modifiers...)
		}
	}
	return r
}
func persistTargetMacros(file string, data targetMacroData) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if len(raw) > macroFileMax {
		return errors.New("macro storage capacity exceeded")
	}
	if file == "" {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".target-macros-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	c := f.Close()
	if err == nil {
		err = c
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), file); err != nil {
		return err
	}
	if err = syncDirectory(filepath.Dir(file)); err != nil {
		logger.Warn().Err(err).Msg("target macros replaced; directory sync failed")
	}
	return nil
}

// OpenWrtInitTargetMacros is called exactly once after the target registry is
// loaded, before the HTTP service begins. Preserve r10 records, including IDs.
func OpenWrtInitTargetMacros(dir string, slots []string) error {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	scopedMacros.Lock()
	defer scopedMacros.Unlock()
	file := ""
	d := targetMacroData{Version: 1, Installation: GetDeviceID(), Targets: map[string][]KeyboardMacro{}}
	fresh := true
	if dir != "" {
		file = filepath.Join(dir, "target-macros-v1.json")
		st, e := os.Lstat(file)
		if e == nil {
			if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > macroFileMax {
				return errors.New("invalid target macro store")
			}
			f, e := os.Open(file)
			if e != nil {
				return e
			}
			defer f.Close()
			fst, e := f.Stat()
			if e != nil || !os.SameFile(st, fst) {
				return errors.New("target macro file changed while opening")
			}
			raw, e := io.ReadAll(io.LimitReader(f, macroFileMax+1))
			if e != nil {
				return e
			}
			if len(raw) > macroFileMax {
				return errors.New("invalid target macro size")
			}
			var loaded targetMacroData
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if dec.Decode(&loaded) != nil || dec.Decode(&struct{}{}) != io.EOF || loaded.Version != 1 || loaded.Installation != d.Installation || loaded.Targets == nil {
				return errors.New("invalid target macro state")
			}
			for id, list := range loaded.Targets {
				if _, e := uuid.Parse(id); e != nil || len(list) > MaxMacrosPerDevice {
					return errors.New("invalid target macro collection")
				}
			}
			d = loaded
			fresh = false
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	if fresh {
		for _, slot := range slots {
			d.Targets[OpenWrtTargetID(d.Installation, slot)] = cloneTargetMacros(config.KeyboardMacros)
		}

	}
	scopedMacros.data = d
	scopedMacros.path = file
	scopedMacros.pending = fresh
	return nil
}
func openWrtTargetMacros(t TargetContext) ([]KeyboardMacro, error) {
	scopedMacros.Lock()
	defer scopedMacros.Unlock()
	if scopedMacros.data.Version != 1 || t.DeviceID != OpenWrtTargetID(scopedMacros.data.Installation, t.Slot) {
		return nil, errors.New("target unavailable")
	}
	return cloneTargetMacros(scopedMacros.data.Targets[t.DeviceID]), nil
}
func setOpenWrtTargetMacros(t TargetContext, p map[string]any) error {
	list, e := parseOpenWrtMacros(p)
	if e != nil {
		return e
	}
	scopedMacros.Lock()
	defer scopedMacros.Unlock()
	if scopedMacros.data.Version != 1 || t.DeviceID != OpenWrtTargetID(scopedMacros.data.Installation, t.Slot) {
		return errors.New("target unavailable")
	}
	data := scopedMacros.data
	data.Targets = make(map[string][]KeyboardMacro, len(scopedMacros.data.Targets)+1)
	for k, v := range scopedMacros.data.Targets {
		data.Targets[k] = v
	}
	data.Targets[t.DeviceID] = list
	if err := persistTargetMacros(scopedMacros.path, data); err != nil {
		return err
	}
	scopedMacros.data = data
	scopedMacros.pending = false
	return nil
}

// Freeze membership before changing the registry so newly added KVMs never
// inherit the r10 global macro template, including across restart.
func OpenWrtFreezeTargetMacros() error {
	scopedMacros.Lock()
	defer scopedMacros.Unlock()
	if !scopedMacros.pending {
		return nil
	}
	if e := persistTargetMacros(scopedMacros.path, scopedMacros.data); e != nil {
		return e
	}
	scopedMacros.pending = false
	return nil
}
