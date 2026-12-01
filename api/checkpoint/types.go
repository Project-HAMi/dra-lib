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

package checkpoint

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
	metav1.TypeMeta

	// DriverName is the DRA driver that owns the checkpoint.
	DriverName string
	// NodeBootID is the Linux boot ID of the node when the checkpoint was last
	// validated; prepared claims from another boot are invalid.
	NodeBootID     string
	Partitioning   *NodePartitioning
	PreparedClaims []PreparedClaim
}

type PreparedClaim struct {
	UID       types.UID
	Name      string
	Namespace string
	State     PrepareState
	Status    *resourcev1.ResourceClaimStatus
	Devices   []PreparedDevice
	NVIDIA    *NVIDIAClaim
}

type PrepareState string

const (
	PrepareStateStarted   PrepareState = "PrepareStarted"
	PrepareStateCompleted PrepareState = "PrepareCompleted"
)

type PreparedDevice struct {
	Device         Device
	ContainerEdits *ContainerEdits
	Partition      *Partition
	AMD            *AMDDevice
	NVIDIA         *NVIDIADevice
}

// Device references the device in the kubelet DRA API.
type Device struct {
	Requests     []string
	PoolName     string
	DeviceName   string
	CDIDeviceIDs []string
}

// +k8s:deepcopy-gen=false
type ContainerEdits struct {
	cdispec.ContainerEdits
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
	Type         PartitionType
	Profile      string
	ParentDevice string
	Memory       *resource.Quantity
	// Cores is the percentage of the parent device's cores.
	Cores  *int32
	AMD    *AMDPartition
	NVIDIA *NVIDIAPartition
}

type PartitionModeKind string

const (
	PartitionModeKindCompute PartitionModeKind = "compute"
	PartitionModeKindMemory  PartitionModeKind = "memory"
	PartitionModeKindMIG     PartitionModeKind = "mig"
)

type NodePartitioning struct {
	Modes []PartitionMode
	AMD   *AMDNodePartitioning
}

type PartitionMode struct {
	// Device is the parent device ID; empty means node-wide.
	Device string
	Kind   PartitionModeKind
	Mode   string
}

type AMDDevice struct {
	// ShareKey identifies the allocation share this device represents.
	ShareKey string
}

type AMDPartition struct {
	// Slot is the partition slot this share was assigned on its GPU.
	Slot *int32
	// ComputeUnits are the CUs given to this share of a whole GPU.
	ComputeUnits []int32
}

type AMDNodePartitioning struct {
	MemoryReload  *AMDMemoryReload
	AssignedSlots []AMDAssignedSlot
}

// AMDMemoryReload records an in-flight KMM driver reload for a memory partition change.
type AMDMemoryReload struct {
	Mode        string
	TriggeredAt metav1.Time
}

// AMDAssignedSlot records the partition slot an allocation share holds.
type AMDAssignedSlot struct {
	GPUIndex int32
	ShareKey string
	Slot     int32
}

type NVIDIAClaim struct {
	// Groups are the device groups of the claim that share a configuration,
	// in prepare order. NVIDIADevice.Group indexes this list.
	Groups []NVIDIADeviceGroup
}

type NVIDIADeviceGroup struct {
	MPSControlDaemonID string
}

type NVIDIADeviceType string

const (
	NVIDIADeviceTypeGPU  NVIDIADeviceType = "gpu"
	NVIDIADeviceTypeMIG  NVIDIADeviceType = "mig"
	NVIDIADeviceTypeVFIO NVIDIADeviceType = "vfio"
)

type NVIDIADevice struct {
	// Group is the index of the device's group in NVIDIAClaim.Groups.
	Group int32
	Type  NVIDIADeviceType
	// UUID is the GPU UUID of gpu and vfio devices.
	UUID string
}

// NVIDIAPartition holds the MIG device identity of a hard partition.
type NVIDIAPartition struct {
	ParentMinor int32
	GIID        int32
	CIID        int32
	MIGUUID     string
}
