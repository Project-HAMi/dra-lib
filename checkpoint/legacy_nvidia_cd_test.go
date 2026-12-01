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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	api "github.com/Project-HAMi/dra-lib/api/checkpoint/v1"
)

// The fixtures were written by the ComputeDomain kubelet plugin's
// checkpointmanager code: V1+V2 is the current layout, V1 only what releases
// before the v2 checkpoint wrote, and 2503rc2 the layout of 25.3.0-rc.2, whose
// v1 claims are lists of device groups with the kubelet proto device.

func nvidiaCDClaim() api.PreparedClaim {
	dev := func(req, name string) api.Device {
		return api.Device{Requests: []string{req}, PoolName: "node-a", DeviceName: name, CDIDeviceIDs: []string{"k8s.compute-domain.nvidia.com/device=" + name}}
	}
	return api.PreparedClaim{
		UID:       "claim-uid-1",
		Name:      "claim-1",
		Namespace: "default",
		State:     api.PrepareStateCompleted,
		Status:    nvidiaCDStatus(),
		Devices: []api.PreparedDevice{
			{Device: dev("channel", "channel-0"), NVIDIA: &api.NVIDIADevice{Group: 0, Type: api.NVIDIADeviceTypeChannel, ID: ptr.To[int32](5)}},
			{Device: dev("daemon", "daemon-0"), NVIDIA: &api.NVIDIADevice{Group: 1, Type: api.NVIDIADeviceTypeDaemon, ID: ptr.To[int32](0)}},
		},
		NVIDIA: &api.NVIDIAClaim{Groups: []api.NVIDIADeviceGroup{
			{Type: api.NVIDIADeviceTypeChannel, ComputeDomain: "domain-a"},
			{Type: api.NVIDIADeviceTypeDaemon, ComputeDomain: "domain-b"},
		}},
	}
}

func nvidiaCDStatus() *resourcev1.ResourceClaimStatus {
	return &resourcev1.ResourceClaimStatus{Allocation: &resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{
		Results: []resourcev1.DeviceRequestAllocationResult{{Request: "channel", Driver: "compute-domain.nvidia.com", Pool: "node-a", Device: "channel-0"}},
	}}}
}

func TestReadMigratesNVIDIAComputeDomain(t *testing.T) {
	started := api.PreparedClaim{UID: "claim-uid-2", Name: "claim-2", Namespace: "team-a", State: api.PrepareStateStarted, Status: nvidiaCDStatus()}
	aborted := api.PreparedClaim{UID: "claim-uid-3", Name: "claim-3", Namespace: "team-a", State: api.PrepareStateAborted, Status: nvidiaCDStatus(),
		AbortedAt: &metav1.Time{Time: time.Unix(1764460800, 0)}}
	oldest := nvidiaCDClaim()
	oldest.Name, oldest.Namespace, oldest.Status = "", "", nil
	// 25.3.0-rc.2 recorded neither status nor names.
	rc2 := oldest

	v1 := nvidiaCDClaim()
	v1.Name, v1.Namespace = "", ""
	for fixture, want := range map[string]*api.Checkpoint{
		"testdata/legacy-nvidia-cd.json":         {DriverName: testDriver, NodeBootID: "boot-id-1", PreparedClaims: []api.PreparedClaim{nvidiaCDClaim(), started, aborted}},
		"testdata/legacy-nvidia-cd-v1.json":      {DriverName: testDriver, PreparedClaims: []api.PreparedClaim{v1}},
		"testdata/legacy-nvidia-cd-2503rc2.json": {DriverName: testDriver, PreparedClaims: []api.PreparedClaim{rc2}},
	} {
		t.Run(fixture, func(t *testing.T) {
			legacy, err := os.ReadFile(fixture)
			require.NoError(t, err)
			s, path := newTestStore(t)
			require.NoError(t, os.WriteFile(path, legacy, 0o600))

			got, err := s.Read()
			require.NoError(t, err)
			assert.Equal(t, want, got)

			again, err := s.Read()
			require.NoError(t, err)
			assert.Equal(t, want, again)
		})
	}
}
