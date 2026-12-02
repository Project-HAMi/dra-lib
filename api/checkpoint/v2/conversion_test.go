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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	v1 "github.com/Project-HAMi/dra-lib/api/checkpoint/v1"
)

func TestConvertFromV1(t *testing.T) {
	aborted := metav1.NewTime(time.Unix(1764460800, 0).UTC())
	status := &resourcev1.ResourceClaimStatus{Allocation: &resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{
		Results: []resourcev1.DeviceRequestAllocationResult{{Request: "gpu", Driver: "gpu.example.com", Pool: "node-a", Device: "gpu-0"}},
	}}}
	share := types.UID("share-1")
	metadata := &v1.DeviceMetadata{
		Attributes:  map[string]resourcev1.DeviceAttribute{"model": {StringValue: ptr.To("x")}},
		NetworkData: &resourcev1.NetworkDeviceData{InterfaceName: "eth1"},
	}
	edits := cdispec.ContainerEdits{Env: []string{"A=1"}}
	memory := resource.MustParse("4Gi")
	in := &v1.Checkpoint{
		DriverName: "gpu.example.com",
		NodeBootID: "boot-1",
		Partitioning: &v1.NodePartitioning{
			Modes: []v1.PartitionMode{{Kind: v1.PartitionModeKindMemory, Mode: "nps4"}},
			AMD:   &v1.AMDNodePartitioning{AssignedSlots: []v1.AMDAssignedSlot{{GPUIndex: 1, ShareKey: "k", Slot: 2}}},
		},
		PreparedClaims: []v1.PreparedClaim{
			{
				UID: "uid-1", Name: "claim-1", Namespace: "ns", State: v1.PrepareStateAborted, AbortedAt: &aborted, Status: status,
				NVIDIA: &v1.NVIDIAClaim{Groups: []v1.NVIDIADeviceGroup{{MPSControlDaemonID: "mps-1"}}},
				Devices: []v1.PreparedDevice{
					{
						Device:         v1.Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=0"}, ShareID: &share, Metadata: metadata},
						ContainerEdits: &v1.ContainerEdits{ContainerEdits: edits},
						Partition:      &v1.Partition{Type: v1.PartitionTypeSoft, Memory: &memory, Cores: ptr.To[int32](50)},
						AMD:            &v1.AMDDevice{ShareKey: "k"},
						NVIDIA:         &v1.NVIDIADevice{Group: 0, Type: v1.NVIDIADeviceTypeGPU, UUID: "GPU-0"},
					},
					{Device: v1.Device{PoolName: "node-a", DeviceName: "gpu-1"}},
				},
			},
			{UID: "uid-2", State: v1.PrepareStateCompleted},
		},
	}
	raw := func(s string) *runtime.RawExtension { return &runtime.RawExtension{Raw: []byte(s)} }
	want := &Checkpoint{
		DriverName: "gpu.example.com",
		NodeBootID: "boot-1",
		Driver:     raw(`{"partitioning":{"modes":[{"kind":"memory","mode":"nps4"}],"amd":{"assignedSlots":[{"gpuIndex":1,"shareKey":"k","slot":2}]}}}`),
		PreparedClaims: []PreparedClaim{
			{
				UID: "uid-1", Name: "claim-1", Namespace: "ns", State: PrepareStateAborted, AbortedAt: &aborted, Status: status,
				Driver: raw(`{"nvidia":{"groups":[{"mpsControlDaemonID":"mps-1"}]}}`),
				Devices: []PreparedDevice{
					{
						Device: Device{Requests: []string{"gpu"}, PoolName: "node-a", DeviceName: "gpu-0", CDIDeviceIDs: []string{"example.com/gpu=0"}, ShareID: &share,
							Metadata: &DeviceMetadata{Attributes: metadata.Attributes, NetworkData: metadata.NetworkData}},
						ContainerEdits: &ContainerEdits{ContainerEdits: edits},
						Driver:         raw(`{"partition":{"type":"Soft","memory":"4Gi","cores":50},"amd":{"shareKey":"k"},"nvidia":{"group":0,"type":"gpu","uuid":"GPU-0"}}`),
					},
					{Device: Device{PoolName: "node-a", DeviceName: "gpu-1"}},
				},
			},
			{UID: "uid-2", State: PrepareStateCompleted},
		},
	}
	got, err := ConvertFromV1(in)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestConvertFromV1CoreOnly(t *testing.T) {
	got, err := ConvertFromV1(&v1.Checkpoint{DriverName: "npu.example.com", PreparedClaims: []v1.PreparedClaim{{UID: "uid-1"}}})
	require.NoError(t, err)
	assert.Equal(t, &Checkpoint{DriverName: "npu.example.com", PreparedClaims: []PreparedClaim{{UID: "uid-1"}}}, got)
}
