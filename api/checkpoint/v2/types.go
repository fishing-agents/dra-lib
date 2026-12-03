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
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	cdispec "tags.cncf.io/container-device-interface/specs-go"
)

// Checkpoint is the persisted state of a DRA kubelet plugin.
// KEP set v2: 4381, 4817, 5075, 5304.
//
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type Checkpoint struct {
	metav1.TypeMeta `json:",inline"`

	// DriverName is the DRA driver that owns the checkpoint (envelope).
	DriverName string `json:"driverName"`
	// Extension names the driver extension whose payloads the checkpoint
	// holds, and its schema version (envelope).
	// +optional
	Extension *ExtensionRef `json:"extension,omitempty"`
	// NodeBootID is the Linux boot ID the prepared claims belong to (4381).
	// +optional
	NodeBootID string `json:"nodeBootID,omitempty"`
	// Driver is the extension's node-level payload.
	// +optional
	Driver *runtime.RawExtension `json:"driver,omitempty"`
	// +optional
	// +listType=map
	// +listMapKey=uid
	PreparedClaims []PreparedClaim `json:"preparedClaims,omitempty"`
}

// ExtensionRef identifies a driver extension and its own schema version.
type ExtensionRef struct {
	Name    string `json:"name"`
	Version int32  `json:"version"`
}

// PreparedClaim is a claim the plugin prepared (4381).
type PreparedClaim struct {
	UID types.UID `json:"uid"`
	// +optional
	Name string `json:"name,omitempty"`
	// +optional
	Namespace string `json:"namespace,omitempty"`
	// +optional
	State PrepareState `json:"state,omitempty"`
	// AbortedAt is when State became PrepareAborted.
	// +optional
	AbortedAt *metav1.Time `json:"abortedAt,omitempty"`
	// +optional
	Status *resourcev1.ResourceClaimStatus `json:"status,omitempty"`
	// +optional
	// +listType=atomic
	Devices []PreparedDevice `json:"devices,omitempty"`
	// Driver is the extension's claim-level payload.
	// +optional
	Driver *runtime.RawExtension `json:"driver,omitempty"`
}

// PrepareState is where a claim is in NodePrepareResources (4381).
type PrepareState string

const (
	PrepareStateStarted   PrepareState = "PrepareStarted"
	PrepareStateCompleted PrepareState = "PrepareCompleted"
	// PrepareStateAborted marks a claim whose prepare was undone; the entry
	// stays until AbortedAt plus a driver-defined TTL so that stale retries of
	// the prepare can be recognised.
	PrepareStateAborted PrepareState = "PrepareAborted"
)

type PreparedDevice struct {
	Device Device `json:"device"`
	// ContainerEdits are the CDI edits the plugin wrote for the device (4381).
	// +optional
	ContainerEdits *ContainerEdits `json:"containerEdits,omitempty"`
	// Driver is the extension's device-level payload.
	// +optional
	Driver *runtime.RawExtension `json:"driver,omitempty"`
}

// Device mirrors k8s.io/dynamic-resource-allocation/kubeletplugin.Device.
type Device struct {
	// +optional
	// +listType=atomic
	Requests   []string `json:"requests,omitempty"`
	PoolName   string   `json:"poolName"`
	DeviceName string   `json:"deviceName"`
	// +optional
	// +listType=atomic
	CDIDeviceIDs []string `json:"cdiDeviceIDs,omitempty"`
	// ShareID identifies the share of a device that several claims share (5075).
	// +optional
	ShareID *types.UID `json:"shareID,omitempty"`
	// Metadata is the device metadata the driver returned to the kubelet.
	// +optional
	Metadata *DeviceMetadata `json:"metadata,omitempty"`
}

// DeviceMetadata mirrors k8s.io/dynamic-resource-allocation/kubeletplugin.DeviceMetadata.
type DeviceMetadata struct {
	// +optional
	Attributes map[string]resourcev1.DeviceAttribute `json:"attributes,omitempty"` // 5304
	// +optional
	NetworkData *resourcev1.NetworkDeviceData `json:"networkData,omitempty"` // 4817
}

// +k8s:deepcopy-gen=false
type ContainerEdits struct {
	cdispec.ContainerEdits `json:",inline"`
}
