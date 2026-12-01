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
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/utils/ptr"

	api "github.com/Project-HAMi/dra-lib/api/checkpoint/v1"
)

// The fixtures were written by the NVIDIA GPU kubelet plugin's checkpointmanager
// code: V1+V2 is what releases with the v2 checkpoint wrote, V1 only what the
// earlier ones wrote.

func nvidiaGPUClaim() api.PreparedClaim {
	dev := func(req, name string) api.Device {
		return api.Device{Requests: []string{req}, PoolName: "node-a", DeviceName: name, CDIDeviceIDs: []string{"k8s.gpu.nvidia.com/device=" + name}}
	}
	vfio := dev("vfio", "gpu-3-vfio")
	vfio.Metadata = &api.DeviceMetadata{Attributes: map[string]resourcev1.DeviceAttribute{
		"resource.kubernetes.io/pciBusID": {StringValue: ptr.To("0000:5e:00.0")},
		"productName":                     {StringValue: ptr.To("NVIDIA A100")},
	}}
	return api.PreparedClaim{
		UID:       "claim-uid-1",
		Name:      "claim-1",
		Namespace: "default",
		State:     api.PrepareStateCompleted,
		Status: &resourcev1.ResourceClaimStatus{Allocation: &resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{
			Results: []resourcev1.DeviceRequestAllocationResult{{Request: "gpu", Driver: "gpu.nvidia.com", Pool: "node-a", Device: "gpu-0"}},
		}}},
		Devices: []api.PreparedDevice{
			{Device: dev("gpu", "gpu-0"), NVIDIA: &api.NVIDIADevice{Group: 0, Type: api.NVIDIADeviceTypeGPU, UUID: "GPU-aaaa"}},
			{
				Device: dev("mig", "gpu-1-mig-1g10gb-2"),
				Partition: &api.Partition{Type: api.PartitionTypeHard, ParentDevice: "GPU-dddd",
					NVIDIA: &api.NVIDIAPartition{ParentMinor: 1, GIID: 2, CIID: 0, MIGUUID: "MIG-cccc", ParentPCIBusID: "0000:3b:00.0"}},
				NVIDIA: &api.NVIDIADevice{Group: 1, Type: api.NVIDIADeviceTypeMIG},
			},
			{Device: vfio, NVIDIA: &api.NVIDIADevice{Group: 2, Type: api.NVIDIADeviceTypeVFIO, UUID: "GPU-eeee", PCIBusID: "0000:5e:00.0"}},
		},
		NVIDIA: &api.NVIDIAClaim{Groups: []api.NVIDIADeviceGroup{
			{TimeSliceApplied: ptr.To(true)},
			{MPSControlDaemonID: "mps-claim-uid-1"},
			{TimeSliceApplied: ptr.To(false)},
		}},
	}
}

func TestReadMigratesNVIDIAGPU(t *testing.T) {
	started := api.PreparedClaim{UID: "claim-uid-2", Name: "claim-2", Namespace: "team-a", State: api.PrepareStateStarted, Status: nvidiaGPUClaim().Status}
	oldest := nvidiaGPUClaim()
	oldest.Name, oldest.Namespace = "", ""
	for fixture, want := range map[string]*api.Checkpoint{
		"testdata/legacy-nvidia-gpu.json":    {DriverName: testDriver, NodeBootID: "boot-id-1", PreparedClaims: []api.PreparedClaim{nvidiaGPUClaim(), started}},
		"testdata/legacy-nvidia-gpu-v1.json": {DriverName: testDriver, PreparedClaims: []api.PreparedClaim{oldest}},
	} {
		t.Run(fixture, func(t *testing.T) {
			legacy, err := os.ReadFile(fixture)
			require.NoError(t, err)
			s, path := newTestStore(t)
			require.NoError(t, os.WriteFile(path, legacy, 0o600))

			got, err := s.Read()
			require.NoError(t, err)
			assert.Equal(t, want, got)

			// What was migrated is what the store reads back.
			again, err := s.Read()
			require.NoError(t, err)
			assert.Equal(t, want, again)
		})
	}
}
