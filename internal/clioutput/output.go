// Package clioutput defines the shared JSON responses for both providers.
package clioutput

import "sort"

type Preview struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Taken  string `json:"taken_local,omitempty"`
	Path   string `json:"path,omitempty"`
	Cached bool   `json:"cached"`
	Source string `json:"source,omitempty"`
	Error  string `json:"error,omitempty"`
}

func List[T any](items []T) map[string]any {
	if items == nil {
		items = []T{}
	}
	return map[string]any{"schema_version": 1, "count": len(items), "items": items}
}

func Previews(items []Preview, kind string, offset, total, failed int) map[string]any {
	result := List(items)
	result["quality"], result["size"] = "preview", kind
	result["offset"], result["total"], result["failed"] = offset, total, failed
	return result
}

type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

func Counts(counts map[string]int) []Count {
	rows := make([]Count, 0, len(counts))
	for value, n := range counts {
		rows = append(rows, Count{value, n})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Count != rows[j].Count {
			return rows[i].Count > rows[j].Count
		}
		return rows[i].Value < rows[j].Value
	})
	return rows
}
