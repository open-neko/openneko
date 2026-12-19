package runnerlink

import (
	"bytes"
	"encoding/json"
	"slices"
)

// Paths turns the folder paths of core into the folder paths of the runner
// service, and back, inside protocol lines.
type Paths struct {
	core, runner [][]byte
}

func NewPaths(core, runner []string) *Paths {
	p := &Paths{}
	order := make([]int, len(core))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return len(core[b]) - len(core[a]) })
	for _, i := range order {
		p.core = append(p.core, quoted(core[i]))
		p.runner = append(p.runner, quoted(runner[i]))
	}
	return p
}

func quoted(s string) []byte {
	b, _ := json.Marshal(s)
	return b[1 : len(b)-1]
}

// ToRunner puts the runner's folders in place of core's.
func (p *Paths) ToRunner(line []byte) []byte { return replaceAll(line, p.core, p.runner) }

// ToCore puts core's folders in place of the runner's.
func (p *Paths) ToCore(line []byte) []byte { return replaceAll(line, p.runner, p.core) }

func replaceAll(line []byte, from, to [][]byte) []byte {
	for i := range from {
		if len(from[i]) > 0 {
			line = bytes.ReplaceAll(line, from[i], to[i])
		}
	}
	return line
}
