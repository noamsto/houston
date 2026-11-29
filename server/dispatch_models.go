package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
)

// dispatchTierModels is one engine's accepted models for one tier.
type dispatchTierModels struct {
	Default string   `json:"default,omitempty"`
	Trial   string   `json:"trial,omitempty"`
	Models  []string `json:"models"`
}

// dispatchModelSet is what the Dispatch form offers and POST accepts: literal
// model ids per engine and tier, in the CLI's engine order.
type dispatchModelSet struct {
	EngineOrder []string
	// Engines is the union of an engine's tier lists, for callers with no tier.
	Engines map[string][]string
	// TierModels is each tier's default, else its first model.
	TierModels map[string]map[string]string
	Tiers      map[string]map[string]dispatchTierModels
}

// dispatchLiteralModelRe is the closed set of characters a model id may use.
// It excludes the glob metacharacters (*?[) that dispatch's tier map allows,
// and a leading "-", so an accepted id is always a literal and never an option
// to dispatch.
var dispatchLiteralModelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@+-]*$`)

// dispatchEngineRe is the shape of an engine id: it reaches argv and the
// launcher, so anything else is dropped.
var dispatchEngineRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

type dispatchModelsJSON struct {
	Engines map[string]struct {
		Tiers map[string]struct {
			Default *string  `json:"default"`
			Trial   *string  `json:"trial"`
			Models  []string `json:"models"`
		} `json:"tiers"`
		Models []string `json:"models"`
	} `json:"engines"`
}

// dispatchEngineKeys returns the keys of the top-level "engines" object in
// document order, which a decoded Go map loses.
func dispatchEngineKeys(raw []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if key != "engines" {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		var keys []string
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name, _ := k.(string)
			keys = append(keys, name)
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, err
			}
		}
		return keys, nil
	}
	return nil, nil
}

// parseDispatchModels turns `dispatch --models --json` into a literal-only
// model set. Glob entries and the regex lists are dropped, never expanded:
// houston offers and accepts only ids it can compare by string equality.
// dispatch already leaves a model whose "needs" condition is unmet out of
// `models`, so the lists are taken as given.
func parseDispatchModels(raw []byte) (dispatchModelSet, error) {
	var in dispatchModelsJSON
	if err := json.Unmarshal(raw, &in); err != nil {
		return dispatchModelSet{}, fmt.Errorf("unparseable dispatch --models output: %w", err)
	}
	keys, err := dispatchEngineKeys(raw)
	if err != nil {
		return dispatchModelSet{}, fmt.Errorf("unparseable dispatch --models output: %w", err)
	}

	out := dispatchModelSet{
		EngineOrder: []string{},
		Engines:     map[string][]string{},
		TierModels:  map[string]map[string]string{},
		Tiers:       map[string]map[string]dispatchTierModels{},
	}
	for _, engine := range keys {
		e, ok := in.Engines[engine]
		if !ok || !dispatchEngineRe.MatchString(engine) {
			continue
		}
		var union []string
		add := func(m string) {
			if dispatchLiteralModelRe.MatchString(m) && !slices.Contains(union, m) {
				union = append(union, m)
			}
		}
		for _, m := range e.Models {
			add(m)
		}
		tiers := map[string]dispatchTierModels{}
		tierDefaults := map[string]string{}
		for _, tier := range dispatchTiers {
			t, ok := e.Tiers[tier]
			if !ok {
				continue
			}
			tm := dispatchTierModels{}
			for _, m := range t.Models {
				if dispatchLiteralModelRe.MatchString(m) && !slices.Contains(tm.Models, m) {
					tm.Models = append(tm.Models, m)
				}
			}
			if t.Trial != nil && dispatchLiteralModelRe.MatchString(*t.Trial) {
				tm.Trial = *t.Trial
				if !slices.Contains(tm.Models, tm.Trial) {
					tm.Models = append(tm.Models, tm.Trial)
				}
			}
			if t.Default != nil && dispatchLiteralModelRe.MatchString(*t.Default) {
				tm.Default = *t.Default
				if !slices.Contains(tm.Models, tm.Default) {
					tm.Models = append([]string{tm.Default}, tm.Models...)
				}
			}
			if len(tm.Models) == 0 {
				continue
			}
			for _, m := range tm.Models {
				add(m)
			}
			tiers[tier] = tm
			tierDefaults[tier] = cmp.Or(tm.Default, tm.Models[0])
		}
		if len(union) == 0 {
			continue
		}
		out.EngineOrder = append(out.EngineOrder, engine)
		out.Engines[engine] = union
		out.TierModels[engine] = tierDefaults
		out.Tiers[engine] = tiers
	}
	if len(out.Engines) == 0 {
		return dispatchModelSet{}, errors.New("dispatch --models lists no usable engine")
	}
	return out, nil
}

// execDispatchModels reads dispatch's tier map, with serverPath as in
// dispatchEnv.
func execDispatchModels(ctx context.Context, serverPath string) (dispatchModelSet, error) {
	ctx, cancel := context.WithTimeout(ctx, dispatchEnginesTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "dispatch", "--models", "--json")
	cmd.Env = dispatchEnv(serverPath)
	out, err := cmd.Output()
	if err != nil {
		return dispatchModelSet{}, fmt.Errorf("dispatch --models --json: %w", err)
	}
	return parseDispatchModels(out)
}

// dispatchModelSet reads the model set once per request, uncached, so one
// request sees one consistent list. On failure the set is empty: there is no
// fallback list.
func (s *Server) dispatchModelSet(ctx context.Context, serverPath string) (dispatchModelSet, error) {
	set, err := s.dispatchModels(ctx, serverPath)
	if err != nil {
		return dispatchModelSet{}, err
	}
	return set, nil
}

// execDispatchAttach reports whether the host's dispatch has `--attach`, with
// serverPath as in dispatchEnv.
func execDispatchAttach(ctx context.Context, serverPath string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, dispatchEnginesTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "dispatch", "--help")
	cmd.Env = dispatchEnv(serverPath)
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("dispatch --help: %w", err)
	}
	return dispatchAttachFlagRe.Match(out), nil
}

var dispatchAttachFlagRe = regexp.MustCompile(`(?m)^\s*--attach\s`)
