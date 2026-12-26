package tokscale

import (
	"bytes"

	"github.com/segmentio/encoding/json"
)

// Graph is the shared tokscale graph output before the collector and the
// desktop reader apply their respective counting rules.
type Graph struct {
	Summary struct {
		Clients []string `json:"clients"`
	} `json:"summary"`
	Contributions []Contribution `json:"contributions"`
}

type Contribution struct {
	Date   string `json:"date"`
	Totals struct {
		Cost float64 `json:"cost"`
	} `json:"totals"`
	TokenBreakdown struct {
		Input      int64 `json:"input"`
		Output     int64 `json:"output"`
		CacheRead  int64 `json:"cacheRead"`
		CacheWrite int64 `json:"cacheWrite"`
		Reasoning  int64 `json:"reasoning"`
	} `json:"tokenBreakdown"`
	Clients []clientContribution `json:"clients"`
}

type clientContribution struct {
	Client  string `json:"client"`
	ModelID string `json:"modelId"`
	Tokens  *struct {
		Input      int64 `json:"input"`
		Output     int64 `json:"output"`
		CacheRead  int64 `json:"cacheRead"`
		CacheWrite int64 `json:"cacheWrite"`
		Reasoning  int64 `json:"reasoning"`
	} `json:"tokens"`
	Cost *float64 `json:"cost"`
}

// ParseGraph sizes the backing storage from raw field counts. These are
// only hints. Uneven days grow independently, and the decoder determines
// lengths even if fields are omitted or escaped.
func ParseGraph(data []byte) (Graph, error) {
	var graph Graph
	n := bytes.Count(data, []byte(`"date"`))
	if n > 0 {
		days := make([]Contribution, n)
		graph.Contributions = days[:0]
		perDay := bytes.Count(data, []byte(`"client"`)) / n
		if perDay > 0 {
			clients := make([]clientContribution, n*perDay)
			for i := range days {
				start := i * perDay
				days[i].Clients = clients[start : start : start+perDay]
			}
		}
	}
	err := json.Unmarshal(data, &graph)
	return graph, err
}
