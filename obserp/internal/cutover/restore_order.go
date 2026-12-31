package cutover

import (
	"bytes"
	"slices"
	"strings"
)

// pg_restore --clean drops objects in reverse TOC order. Drop parent keys
// before inherited partition keys so the latter have already been removed.
// Key definitions use ONLY on their own tables and can be created in either
// order. The later INDEX ATTACH entries still join them.
func orderPartitionConstraints(list []byte) []byte {
	type entry struct {
		id, line   string
		constraint bool
		attachment bool
		deps       []string
	}
	var entries []entry
	positions := make(map[string]int)
	for line := range strings.Lines(string(list)) {
		if deps, ok := strings.CutPrefix(line, ";\tdepends on:"); ok && len(entries) > 0 {
			entries[len(entries)-1].deps = strings.Fields(deps)
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] == ";" {
			continue
		}
		id, ok := strings.CutSuffix(fields[0], ";")
		if !ok {
			continue
		}
		positions[id] = len(entries)
		entries = append(entries, entry{
			id:         id,
			line:       strings.TrimSuffix(line, "\n"),
			constraint: fields[3] == "CONSTRAINT",
			attachment: len(fields) > 4 && fields[3] == "INDEX" && fields[4] == "ATTACH",
		})
	}
	parents := make(map[string]string)
	for _, e := range entries {
		if !e.attachment {
			continue
		}
		for _, id := range e.deps {
			child, ok := positions[id]
			if !ok || !entries[child].constraint {
				continue
			}
			for _, dep := range entries[child].deps {
				parent, ok := positions[dep]
				if ok && parent < child && entries[parent].constraint && slices.Contains(e.deps, dep) {
					parents[id] = dep
				}
			}
		}
	}
	if len(parents) == 0 {
		return nil
	}
	children := make(map[string][]entry)
	for _, e := range entries {
		if parent, ok := parents[e.id]; ok {
			children[parent] = append(children[parent], e)
		}
	}
	var ordered bytes.Buffer
	var emit func(entry)
	emit = func(e entry) {
		for _, child := range children[e.id] {
			emit(child)
		}
		ordered.WriteString(e.line)
		ordered.WriteByte('\n')
	}
	for _, e := range entries {
		if _, isChild := parents[e.id]; !isChild {
			emit(e)
		}
	}
	return ordered.Bytes()
}
