/*
Copyright 2026 The HAMi Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package checkpointtest

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Project-HAMi/dra-lib/checkpoint"
)

// exampleDevice is version 2 of an example extension: version 1 stored the
// share as {"share":{"key":...}}.
type exampleDevice struct {
	ShareKey string `json:"shareKey,omitempty"`
	Slot     *int32 `json:"slot,omitempty"`
}

type exampleNode struct {
	Modes []string `json:"modes,omitempty"`
}

func exampleExtension() checkpoint.Extension[exampleNode, checkpoint.None, exampleDevice] {
	return checkpoint.Extension[exampleNode, checkpoint.None, exampleDevice]{
		Name:    "gpu.example.com",
		Version: 2,
		Node:    checkpoint.JSONCodec[exampleNode]{},
		Device:  checkpoint.JSONCodec[exampleDevice]{},
		Migrations: map[int]func(*checkpoint.RawPayloads) error{1: func(raw *checkpoint.RawPayloads) error {
			for uid, devices := range raw.Devices {
				for j, d := range devices {
					if d == nil {
						continue
					}
					var old struct {
						Share *struct {
							Key string `json:"key"`
						} `json:"share"`
						Slot *int32 `json:"slot"`
					}
					if err := json.Unmarshal(d, &old); err != nil {
						return err
					}
					next := exampleDevice{Slot: old.Slot}
					if old.Share != nil {
						next.ShareKey = old.Share.Key
					}
					data, err := json.Marshal(next)
					if err != nil {
						return err
					}
					raw.Devices[uid][j] = data
				}
			}
			return nil
		}},
		Legacy: []func([]byte) (*checkpoint.Checkpoint[exampleNode, checkpoint.None, exampleDevice], error){
			func(data []byte) (*checkpoint.Checkpoint[exampleNode, checkpoint.None, exampleDevice], error) {
				var old struct {
					Mode string `json:"activeMode"`
				}
				if err := json.Unmarshal(data, &old); err != nil || old.Mode == "" {
					return nil, errors.Join(checkpoint.ErrNotThisLayout, err)
				}
				return &checkpoint.Checkpoint[exampleNode, checkpoint.None, exampleDevice]{Node: &exampleNode{Modes: []string{old.Mode}}}, nil
			},
		},
	}
}

func FuzzTestExtension(f *testing.F) {
	FuzzExtension(f, exampleExtension(),
		[]byte(`{"share":{"key":"claim/req/dev/"},"slot":1}`),
		[]byte(`{"shareKey":"k","slot":2}`),
		[]byte(`{"modes":["nps4"]}`),
		[]byte(`{"activeMode":"spx"}`),
	)
}
