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
	"encoding/json"
	"fmt"

	"k8s.io/apimachinery/pkg/runtime"

	v1 "github.com/Project-HAMi/dra-lib/api/checkpoint/v1"
)

// ConvertFromV1 converts a v1 checkpoint to v2. The core fields carry over
// unchanged. The vendor sections of v1, which have no place in the core, move
// verbatim into the driver payloads, keeping their v1 JSON keys:
//
//   - node:   {"partitioning": ...}
//   - claim:  {"nvidia": ...}
//   - device: {"partition": ..., "amd": ..., "nvidia": ...}
//
// That shape is version 1 of every driver extension. The result has no
// Extension reference; the store sets it to the extension it registers. It
// shares slices, maps and CDI edits with in.
func ConvertFromV1(in *v1.Checkpoint) (*Checkpoint, error) {
	out := &Checkpoint{
		DriverName: in.DriverName,
		NodeBootID: in.NodeBootID,
	}
	var err error
	if out.Driver, err = payload(v1NodePayload{Partitioning: in.Partitioning}); err != nil {
		return nil, fmt.Errorf("node payload: %w", err)
	}
	if len(in.PreparedClaims) > 0 {
		out.PreparedClaims = make([]PreparedClaim, len(in.PreparedClaims))
	}
	for i := range in.PreparedClaims {
		from, to := &in.PreparedClaims[i], &out.PreparedClaims[i]
		*to = PreparedClaim{
			UID:       from.UID,
			Name:      from.Name,
			Namespace: from.Namespace,
			State:     PrepareState(from.State),
			AbortedAt: from.AbortedAt.DeepCopy(),
			Status:    from.Status.DeepCopy(),
		}
		if to.Driver, err = payload(v1ClaimPayload{NVIDIA: from.NVIDIA}); err != nil {
			return nil, fmt.Errorf("claim %s payload: %w", from.UID, err)
		}
		if len(from.Devices) > 0 {
			to.Devices = make([]PreparedDevice, len(from.Devices))
		}
		for j := range from.Devices {
			d := &from.Devices[j]
			dev := PreparedDevice{Device: Device{
				Requests:     d.Device.Requests,
				PoolName:     d.Device.PoolName,
				DeviceName:   d.Device.DeviceName,
				CDIDeviceIDs: d.Device.CDIDeviceIDs,
				ShareID:      d.Device.ShareID,
			}}
			if m := d.Device.Metadata; m != nil {
				dev.Device.Metadata = &DeviceMetadata{Attributes: m.Attributes, NetworkData: m.NetworkData}
			}
			if d.ContainerEdits != nil {
				dev.ContainerEdits = &ContainerEdits{ContainerEdits: d.ContainerEdits.ContainerEdits}
			}
			if dev.Driver, err = payload(v1DevicePayload{Partition: d.Partition, AMD: d.AMD, NVIDIA: d.NVIDIA}); err != nil {
				return nil, fmt.Errorf("claim %s device %d payload: %w", from.UID, j, err)
			}
			to.Devices[j] = dev
		}
	}
	return out, nil
}

type v1NodePayload struct {
	Partitioning *v1.NodePartitioning `json:"partitioning,omitempty"`
}

func (p v1NodePayload) empty() bool { return p.Partitioning == nil }

type v1ClaimPayload struct {
	NVIDIA *v1.NVIDIAClaim `json:"nvidia,omitempty"`
}

func (p v1ClaimPayload) empty() bool { return p.NVIDIA == nil }

type v1DevicePayload struct {
	Partition *v1.Partition    `json:"partition,omitempty"`
	AMD       *v1.AMDDevice    `json:"amd,omitempty"`
	NVIDIA    *v1.NVIDIADevice `json:"nvidia,omitempty"`
}

func (p v1DevicePayload) empty() bool { return p.Partition == nil && p.AMD == nil && p.NVIDIA == nil }

// payload returns the JSON of a v1 vendor section, or nil if it is empty.
func payload[T interface{ empty() bool }](p T) (*runtime.RawExtension, error) {
	if p.empty() {
		return nil, nil
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return &runtime.RawExtension{Raw: raw}, nil
}
