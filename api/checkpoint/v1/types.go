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

package v1

import (
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	cdispec "tags.cncf.io/container-device-interface/specs-go"
)

// Checkpoint is the persisted state of a DRA kubelet plugin: the devices
// prepared for each ResourceClaim and the node-level partition configuration
// the driver applied.
//
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type Checkpoint struct {
	metav1.TypeMeta `json:",inline"`

	// DriverName is the DRA driver that owns the checkpoint.
	DriverName string `json:"driverName"`
	// NodeBootID is the Linux boot ID of the node when the checkpoint was last
	// validated; prepared claims from another boot are invalid.
	// +optional
	NodeBootID string `json:"nodeBootID,omitempty"`
	// +optional
	Partitioning *NodePartitioning `json:"partitioning,omitempty"`
	// +optional
	// +listType=map
	// +listMapKey=uid
	PreparedClaims []PreparedClaim `json:"preparedClaims,omitempty"`
}

type PreparedClaim struct {
	UID types.UID `json:"uid"`
	// +optional
	Name string `json:"name,omitempty"`
	// +optional
	Namespace string `json:"namespace,omitempty"`
	// +optional
	State PrepareState `json:"state,omitempty"`
	// +optional
	Status *resourcev1.ResourceClaimStatus `json:"status,omitempty"`
	// +optional
	// +listType=atomic
	Devices []PreparedDevice `json:"devices,omitempty"`
	// +optional
	NVIDIA *NVIDIAClaim `json:"nvidia,omitempty"`
	// AbortedAt is when the claim entered PrepareStateAborted.
	// +optional
	AbortedAt *metav1.Time `json:"abortedAt,omitempty"`
}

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
	// +optional
	ContainerEdits *ContainerEdits `json:"containerEdits,omitempty"`
	// +optional
	Partition *Partition `json:"partition,omitempty"`
	// +optional
	AMD *AMDDevice `json:"amd,omitempty"`
	// +optional
	NVIDIA *NVIDIADevice `json:"nvidia,omitempty"`
}

// Device references the device in the kubelet DRA API.
type Device struct {
	// +optional
	// +listType=atomic
	Requests   []string `json:"requests,omitempty"`
	PoolName   string   `json:"poolName"`
	DeviceName string   `json:"deviceName"`
	// +optional
	// +listType=atomic
	CDIDeviceIDs []string `json:"cdiDeviceIDs,omitempty"`
	// ShareID identifies the share of a device that several claims share.
	// +optional
	ShareID *types.UID `json:"shareID,omitempty"`
	// Metadata is the device metadata the driver returned to the kubelet.
	// +optional
	Metadata *DeviceMetadata `json:"metadata,omitempty"`
}

// DeviceMetadata mirrors the kubelet DRA API's device metadata.
type DeviceMetadata struct {
	// +optional
	Attributes map[string]resourcev1.DeviceAttribute `json:"attributes,omitempty"`
	// +optional
	NetworkData *resourcev1.NetworkDeviceData `json:"networkData,omitempty"`
}

// +k8s:deepcopy-gen=false
type ContainerEdits struct {
	cdispec.ContainerEdits `json:",inline"`
}

type PartitionType string

const (
	// PartitionTypeSoft is a share enforced by software limits, such as
	// memory and core percent of the parent device.
	PartitionTypeSoft PartitionType = "Soft"
	// PartitionTypeHard is a partition created by the device itself (NVIDIA
	// MIG, AMD compute/memory partition, Ascend vNPU template).
	PartitionTypeHard PartitionType = "Hard"
)

// Partition describes the part of a parent device a prepared device represents.
type Partition struct {
	Type PartitionType `json:"type"`
	// +optional
	Profile string `json:"profile,omitempty"`
	// +optional
	ParentDevice string `json:"parentDevice,omitempty"`
	// +optional
	Memory *resource.Quantity `json:"memory,omitempty"`
	// Cores is the percentage of the parent device's cores.
	// +optional
	Cores *int32 `json:"cores,omitempty"`
	// +optional
	AMD *AMDPartition `json:"amd,omitempty"`
	// +optional
	NVIDIA *NVIDIAPartition `json:"nvidia,omitempty"`
}

type PartitionModeKind string

const (
	PartitionModeKindCompute PartitionModeKind = "compute"
	PartitionModeKindMemory  PartitionModeKind = "memory"
	PartitionModeKindMIG     PartitionModeKind = "mig"
)

type NodePartitioning struct {
	// +optional
	// +listType=map
	// +listMapKey=device
	// +listMapKey=kind
	Modes []PartitionMode `json:"modes,omitempty"`
	// +optional
	AMD *AMDNodePartitioning `json:"amd,omitempty"`
}

type PartitionMode struct {
	// Device is the parent device ID; empty means node-wide.
	// +optional
	Device string            `json:"device,omitempty"`
	Kind   PartitionModeKind `json:"kind"`
	Mode   string            `json:"mode"`
}

type AMDDevice struct {
	// ShareKey identifies the allocation share this device represents.
	// +optional
	ShareKey string `json:"shareKey,omitempty"`
}

type AMDPartition struct {
	// Slot is the partition slot this share was assigned on its GPU.
	// +optional
	Slot *int32 `json:"slot,omitempty"`
	// ComputeUnits are the CUs given to this share of a whole GPU.
	// +optional
	// +listType=atomic
	ComputeUnits []int32 `json:"computeUnits,omitempty"`
}

type AMDNodePartitioning struct {
	// +optional
	MemoryReload *AMDMemoryReload `json:"memoryReload,omitempty"`
	// +optional
	// +listType=atomic
	AssignedSlots []AMDAssignedSlot `json:"assignedSlots,omitempty"`
}

// AMDMemoryReload records an in-flight KMM driver reload for a memory partition change.
type AMDMemoryReload struct {
	Mode        string      `json:"mode"`
	TriggeredAt metav1.Time `json:"triggeredAt"`
}

// AMDAssignedSlot records the partition slot an allocation share holds.
type AMDAssignedSlot struct {
	GPUIndex int32  `json:"gpuIndex"`
	ShareKey string `json:"shareKey"`
	Slot     int32  `json:"slot"`
}

type NVIDIAClaim struct {
	// Groups are the device groups of the claim that share a configuration,
	// in prepare order. NVIDIADevice.Group indexes this list.
	// +optional
	// +listType=atomic
	Groups []NVIDIADeviceGroup `json:"groups,omitempty"`
}

type NVIDIADeviceGroup struct {
	// +optional
	MPSControlDaemonID string `json:"mpsControlDaemonID,omitempty"`
	// MPSApplied records whether MPS was applied to the group. Unset in
	// checkpoints that predate it.
	// +optional
	MPSApplied *bool `json:"mpsApplied,omitempty"`
	// TimeSliceApplied records whether time-slicing was applied to the group.
	// Unset in checkpoints that predate it, which implied time-slicing.
	// +optional
	TimeSliceApplied *bool `json:"timeSliceApplied,omitempty"`
	// Type is the device type of the group's ComputeDomain config.
	// +optional
	Type NVIDIADeviceType `json:"type,omitempty"`
	// ComputeDomain is the ID of the ComputeDomain the group belongs to.
	// +optional
	ComputeDomain string `json:"computeDomain,omitempty"`
}

type NVIDIADeviceType string

const (
	NVIDIADeviceTypeGPU  NVIDIADeviceType = "gpu"
	NVIDIADeviceTypeMIG  NVIDIADeviceType = "mig"
	NVIDIADeviceTypeVFIO NVIDIADeviceType = "vfio"
	// ComputeDomain devices: an IMEX channel or the daemon of a domain.
	NVIDIADeviceTypeChannel NVIDIADeviceType = "channel"
	NVIDIADeviceTypeDaemon  NVIDIADeviceType = "daemon"
)

type NVIDIADevice struct {
	// Group is the index of the device's group in NVIDIAClaim.Groups.
	Group int32            `json:"group"`
	Type  NVIDIADeviceType `json:"type"`
	// UUID is the GPU UUID of gpu and vfio devices.
	// +optional
	UUID string `json:"uuid,omitempty"`
	// PCIBusID is the PCI bus ID of vfio devices.
	// +optional
	PCIBusID string `json:"pciBusID,omitempty"`
	// ID is the IMEX channel or daemon ID of channel and daemon devices.
	// +optional
	ID *int32 `json:"id,omitempty"`
}

// NVIDIAPartition holds the MIG device identity of a hard partition.
type NVIDIAPartition struct {
	ParentMinor int32  `json:"parentMinor"`
	GIID        int32  `json:"giID"`
	CIID        int32  `json:"ciID"`
	MIGUUID     string `json:"migUUID"`
	// ParentPCIBusID is the PCI bus ID of the parent GPU.
	// +optional
	ParentPCIBusID string `json:"parentPCIBusID,omitempty"`
}
