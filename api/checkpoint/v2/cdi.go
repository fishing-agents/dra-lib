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

package v2

import "encoding/json"

// DeepCopyInto copies the CDI container edits, which have no generated deep
// copy, through a JSON round trip.
func (in *ContainerEdits) DeepCopyInto(out *ContainerEdits) {
	data, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	*out = ContainerEdits{}
	if err := json.Unmarshal(data, out); err != nil {
		panic(err)
	}
}

func (in *ContainerEdits) DeepCopy() *ContainerEdits {
	if in == nil {
		return nil
	}
	out := new(ContainerEdits)
	in.DeepCopyInto(out)
	return out
}
