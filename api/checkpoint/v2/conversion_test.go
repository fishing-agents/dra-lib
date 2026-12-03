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

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	cdispec "tags.cncf.io/container-device-interface/specs-go"
)

func TestConvertFromV1(t *testing.T) {
	in := `{"apiVersion":"checkpoint.internal.example.com/v1","kind":"Checkpoint","driverName":"gpu.example.com","nodeBootID":"boot-1",` +
		`"gpu":{"modes":["nps4"]},"preparedClaims":[` +
		`{"uid":"uid-1","name":"claim-1","namespace":"ns","state":"PrepareAborted","abortedAt":"2025-11-30T00:00:00Z",` +
		`"status":{"allocation":{"devices":{"results":[{"request":"gpu","driver":"gpu.example.com","pool":"node-a","device":"gpu-0"}]}}},` +
		`"gpu":{"groups":["mps-1"]},"devices":[` +
		`{"device":{"requests":["gpu"],"poolName":"node-a","deviceName":"gpu-0","cdiDeviceIDs":["example.com/gpu=0"],"shareID":"share-1",` +
		`"metadata":{"attributes":{"model":{"string":"x"}},"networkData":{"interfaceName":"eth1"}}},` +
		`"containerEdits":{"env":["A=1"]},"gpu":{"slot":1},"other":{"x":true}},` +
		`{"device":{"poolName":"node-a","deviceName":"gpu-1"},"gpu":null}]},` +
		`{"uid":"uid-2","state":"PrepareCompleted","driver":{"x":1}}]}`
	var aborted metav1.Time
	require.NoError(t, aborted.UnmarshalJSON([]byte(`"2025-11-30T00:00:00Z"`)))
	raw := func(s string) *runtime.RawExtension { return &runtime.RawExtension{Raw: []byte(s)} }
	want := &Checkpoint{
		DriverName: "gpu.example.com",
		NodeBootID: "boot-1",
		Driver:     raw(`{"gpu":{"modes":["nps4"]}}`),
		PreparedClaims: []PreparedClaim{
			{
				UID: "uid-1", Name: "claim-1", Namespace: "ns", State: PrepareStateAborted, AbortedAt: &aborted,
				Status: &resourcev1.ResourceClaimStatus{Allocation: &resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{
					Results: []resourcev1.DeviceRequestAllocationResult{{Request: "gpu", Driver: "gpu.example.com", Pool: "node-a", Device: "gpu-0"}},
				}}},
				Driver: raw(`{"gpu":{"groups":["mps-1"]}}`),
				Devices: []PreparedDevice{
					{
						Device: Device{
							Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=0"}, ShareID: ptr.To(types.UID("share-1")),
							Metadata: &DeviceMetadata{
								Attributes:  map[string]resourcev1.DeviceAttribute{"model": {StringValue: ptr.To("x")}},
								NetworkData: &resourcev1.NetworkDeviceData{InterfaceName: "eth1"},
							},
						},
						ContainerEdits: &ContainerEdits{ContainerEdits: cdispec.ContainerEdits{Env: []string{"A=1"}}},
						Driver:         raw(`{"gpu":{"slot":1},"other":{"x":true}}`),
					},
					{Device: Device{PoolName: "node-a", DeviceName: "gpu-1"}},
				},
			},
			// v1 has no "driver" member: it is the driver's, like any other.
			{UID: "uid-2", State: PrepareStateCompleted, Driver: raw(`{"driver":{"x":1}}`)},
		},
	}
	got, err := ConvertFromV1([]byte(in))
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestConvertFromV1CoreOnly(t *testing.T) {
	got, err := ConvertFromV1([]byte(`{"driverName":"npu.example.com","preparedClaims":[{"uid":"uid-1"}]}`))
	require.NoError(t, err)
	assert.Equal(t, &Checkpoint{DriverName: "npu.example.com", PreparedClaims: []PreparedClaim{{UID: "uid-1"}}}, got)
}

func TestConvertFromV1Invalid(t *testing.T) {
	for _, in := range []string{``, `[]`, `{"preparedClaims":{}}`, `{"preparedClaims":[{"devices":[1]}]}`} {
		_, err := ConvertFromV1([]byte(in))
		assert.Error(t, err, in)
	}
}
