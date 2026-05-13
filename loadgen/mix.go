package main

import (
	"fmt"
	"strconv"
	"strings"
)

var requestKinds = []string{"light", "medium", "heavy"}

type requestMixEntry struct {
	Kind      string
	Weight    int
	Threshold int
}

type requestMix struct {
	Entries []requestMixEntry
	Total   int
}

func parseRequestMix(spec string) (requestMix, error) {
	weights := map[string]int{
		"light":  50,
		"medium": 30,
		"heavy":  20,
	}

	if strings.TrimSpace(spec) != "" {
		for _, part := range strings.Split(spec, ",") {
			item := strings.TrimSpace(part)
			if item == "" {
				continue
			}

			pieces := strings.SplitN(item, "=", 2)
			if len(pieces) != 2 {
				return requestMix{}, fmt.Errorf("invalid mix item: %s", item)
			}

			kind := strings.ToLower(strings.TrimSpace(pieces[0]))
			value, err := strconv.Atoi(strings.TrimSpace(pieces[1]))
			if err != nil {
				return requestMix{}, fmt.Errorf("invalid weight for %s: %w", kind, err)
			}
			if value < 0 {
				return requestMix{}, fmt.Errorf("weight must be non-negative for %s", kind)
			}

			weights[kind] = value
		}
	}

	mix := requestMix{}
	for _, kind := range requestKinds {
		mix.Total += weights[kind]
		mix.Entries = append(mix.Entries, requestMixEntry{
			Kind:      kind,
			Weight:    weights[kind],
			Threshold: mix.Total,
		})
	}

	if mix.Total <= 0 {
		return requestMix{}, fmt.Errorf("request mix must have positive total weight")
	}

	return mix, nil
}

func (m requestMix) pick(sequence uint64) string {
	if m.Total == 0 {
		return "medium"
	}

	value := int(sequence % uint64(m.Total))
	for _, entry := range m.Entries {
		if value < entry.Threshold {
			return entry.Kind
		}
	}
	return "medium"
}

func (m requestMix) toJSON() map[string]float64 {
	out := make(map[string]float64, len(m.Entries))
	if m.Total == 0 {
		return out
	}

	for _, entry := range m.Entries {
		out[entry.Kind] = float64(entry.Weight) / float64(m.Total)
	}
	return out
}
