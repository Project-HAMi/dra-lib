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

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
//
// The checksum follows k8s.io/kubernetes pkg/kubelet/checkpointmanager/checksum
// (Copyright The Kubernetes Authors, Apache-2.0).

package checkpoint

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"reflect"
	"slices"
	"strconv"

	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/dump"
	"k8s.io/klog/v2"
	cdispec "tags.cncf.io/container-device-interface/specs-go"

	api "github.com/fishing-agents/dra-lib/api/checkpoint/v1"
)

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
//
// legacyFile is the union of the checksum-wrapped JSON layouts that DRA
// drivers wrote through the kubelet checkpointmanager: v1 claims as device
// lists (AMD, Ascend) or as claim objects (NVIDIA), and NVIDIA's v2.
type legacyFile struct {
	V1 *struct {
		PreparedClaims   map[string]json.RawMessage `json:"preparedClaims"`
		ActiveMemoryMode string                     `json:"activeMemoryMode"`
		GPUComputeModes  map[int]string             `json:"gpuComputeModes"`
		MemoryReload     *struct {
			Mode            string `json:"mode"`
			TriggeredAtUnix int64  `json:"triggeredAtUnix"`
		} `json:"memoryReload"`
		AssignedSlots map[int]map[string]int32 `json:"assignedSlots"`
	} `json:"v1"`
	V2 *struct {
		PreparedClaims map[string]legacyClaim `json:"preparedClaims"`
		NodeBootID     string                 `json:"nodeBootID"`
	} `json:"v2"`
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
type legacyListDevice struct {
	RequestNames   []string                `json:"request_names"`
	PoolName       string                  `json:"pool_name"`
	DeviceName     string                  `json:"device_name"`
	CDIDeviceIDs   []string                `json:"cdi_device_ids"`
	ContainerEdits *cdispec.ContainerEdits `json:"ContainerEdits"`
	PartitionSlot  *int32                  `json:"partitionSlot"`
	ShareKey       string                  `json:"shareKey"`
	ComputeUnits   []int32                 `json:"computeUnits"`
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
type legacyClaim struct {
	CheckpointState string                         `json:"checkpointState"`
	Status          resourcev1.ResourceClaimStatus `json:"status"`
	PreparedDevices []*struct {
		Devices []struct {
			HAMiGPU *legacyUUIDDevice `json:"hami-gpu"`
			GPU     *legacyUUIDDevice `json:"gpu"`
			VFIO    *legacyUUIDDevice `json:"vfio"`
			MIG     *struct {
				Concrete *struct {
					ParentMinor int32  `json:"parentMinor"`
					GIID        int32  `json:"giId"`
					CIID        int32  `json:"ciId"`
					MIGUUID     string `json:"migUUID"`
					ParentUUID  string `json:"parentUUID"`
				} `json:"concrete"`
				Device legacyDevice `json:"device"`
			} `json:"mig"`
		} `json:"devices"`
		ConfigState struct {
			MPSControlDaemonID string `json:"mpsControlDaemonID"`
		} `json:"configState"`
	} `json:"preparedDevices"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
type legacyUUIDDevice struct {
	Info *struct {
		UUID string `json:"uuid"`
	} `json:"info"`
	Device legacyDevice `json:"device"`
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
//
// legacyDevice is k8s.io/dynamic-resource-allocation/kubeletplugin.Device,
// which has no JSON tags.
type legacyDevice struct {
	Requests     []string
	PoolName     string
	DeviceName   string
	CDIDeviceIDs []string
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
func isLegacy(data []byte) bool {
	var probe struct {
		APIVersion string           `json:"apiVersion"`
		Checksum   *json.RawMessage `json:"checksum"`
	}
	return json.Unmarshal(data, &probe) == nil && probe.APIVersion == "" && probe.Checksum != nil
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
//
// migrateLegacy converts a legacy checkpoint and writes it in the current
// format. A legacy file with a bad checksum is an error and is not modified.
func (s *Store) migrateLegacy(data []byte) (*api.Checkpoint, error) {
	checkpoint, err := readLegacy(data)
	if err != nil {
		return nil, fmt.Errorf("read legacy checkpoint %s: %w", s.path, err)
	}
	checkpoint.DriverName = s.driverName
	klog.Warningf("Checkpoint %s is in the legacy kubelet checkpointmanager format, which is deprecated and will be removed in a future version; migrating it to %s/%s.", s.path, s.gvk.Group, "v1")
	if err := s.Write(checkpoint); err != nil {
		return nil, err
	}
	return checkpoint, nil
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
func readLegacy(data []byte) (*api.Checkpoint, error) {
	if err := verifyLegacyChecksums(data); err != nil {
		return nil, err
	}
	var file legacyFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	checkpoint := &api.Checkpoint{}
	switch {
	case file.V2 != nil:
		checkpoint.NodeBootID = file.V2.NodeBootID
		for _, uid := range slices.Sorted(maps.Keys(file.V2.PreparedClaims)) {
			checkpoint.PreparedClaims = append(checkpoint.PreparedClaims, legacyClaimToAPI(uid, file.V2.PreparedClaims[uid], false))
		}
	case file.V1 != nil:
		v1 := file.V1
		for _, uid := range slices.Sorted(maps.Keys(v1.PreparedClaims)) {
			claim, err := legacyV1ClaimToAPI(uid, v1.PreparedClaims[uid])
			if err != nil {
				return nil, fmt.Errorf("claim %s: %w", uid, err)
			}
			checkpoint.PreparedClaims = append(checkpoint.PreparedClaims, claim)
		}
		partitioning := &api.NodePartitioning{}
		if v1.ActiveMemoryMode != "" {
			partitioning.Modes = append(partitioning.Modes, api.PartitionMode{Kind: api.PartitionModeKindMemory, Mode: v1.ActiveMemoryMode})
		}
		for _, gpu := range slices.Sorted(maps.Keys(v1.GPUComputeModes)) {
			partitioning.Modes = append(partitioning.Modes, api.PartitionMode{
				Device: strconv.Itoa(gpu), Kind: api.PartitionModeKindCompute, Mode: v1.GPUComputeModes[gpu],
			})
		}
		amd := &api.AMDNodePartitioning{}
		if r := v1.MemoryReload; r != nil {
			amd.MemoryReload = &api.AMDMemoryReload{Mode: r.Mode, TriggeredAt: metav1.Unix(r.TriggeredAtUnix, 0)}
		}
		for gpu, slots := range v1.AssignedSlots {
			for key, slot := range slots {
				amd.AssignedSlots = append(amd.AssignedSlots, api.AMDAssignedSlot{GPUIndex: int32(gpu), ShareKey: key, Slot: slot})
			}
		}
		slices.SortFunc(amd.AssignedSlots, func(a, b api.AMDAssignedSlot) int {
			return cmp.Or(cmp.Compare(a.GPUIndex, b.GPUIndex), cmp.Compare(a.ShareKey, b.ShareKey))
		})
		if amd.MemoryReload != nil || amd.AssignedSlots != nil {
			partitioning.AMD = amd
		}
		if partitioning.Modes != nil || partitioning.AMD != nil {
			checkpoint.Partitioning = partitioning
		}
	}
	return checkpoint, nil
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
func legacyV1ClaimToAPI(uid string, raw json.RawMessage) (api.PreparedClaim, error) {
	if raw = bytes.TrimSpace(raw); len(raw) > 0 && raw[0] == '{' {
		var claim legacyClaim
		if err := json.Unmarshal(raw, &claim); err != nil {
			return api.PreparedClaim{}, err
		}
		return legacyClaimToAPI(uid, claim, true), nil
	}
	var devices []legacyListDevice
	if err := json.Unmarshal(raw, &devices); err != nil {
		return api.PreparedClaim{}, err
	}
	claim := api.PreparedClaim{UID: types.UID(uid)}
	for _, d := range devices {
		device := api.PreparedDevice{
			Device: api.Device{Requests: d.RequestNames, PoolName: d.PoolName, DeviceName: d.DeviceName, CDIDeviceIDs: d.CDIDeviceIDs},
		}
		if d.ContainerEdits != nil {
			device.ContainerEdits = &api.ContainerEdits{ContainerEdits: *d.ContainerEdits}
		}
		if d.PartitionSlot != nil || len(d.ComputeUnits) > 0 {
			device.Partition = &api.Partition{Type: api.PartitionTypeSoft, AMD: &api.AMDPartition{Slot: d.PartitionSlot, ComputeUnits: d.ComputeUnits}}
			if d.PartitionSlot != nil {
				device.Partition.Type = api.PartitionTypeHard
			}
		}
		if d.ShareKey != "" {
			device.AMD = &api.AMDDevice{ShareKey: d.ShareKey}
		}
		claim.Devices = append(claim.Devices, device)
	}
	return claim, nil
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
//
// legacyClaimToAPI converts an NVIDIA claim. v1 claims carry no state and
// were always completed.
func legacyClaimToAPI(uid string, c legacyClaim, v1 bool) api.PreparedClaim {
	claim := api.PreparedClaim{
		UID:       types.UID(uid),
		Name:      c.Name,
		Namespace: c.Namespace,
		State:     api.PrepareState(c.CheckpointState),
	}
	if status := c.Status; !reflect.DeepEqual(status, resourcev1.ResourceClaimStatus{}) {
		claim.Status = &status
	}
	if v1 {
		claim.State = api.PrepareStateCompleted
	}
	for _, group := range c.PreparedDevices {
		if group == nil {
			continue
		}
		if claim.NVIDIA == nil {
			claim.NVIDIA = &api.NVIDIAClaim{}
		}
		index := int32(len(claim.NVIDIA.Groups))
		claim.NVIDIA.Groups = append(claim.NVIDIA.Groups, api.NVIDIADeviceGroup{MPSControlDaemonID: group.ConfigState.MPSControlDaemonID})
		for _, d := range group.Devices {
			nvidia := &api.NVIDIADevice{Group: index}
			device := api.PreparedDevice{NVIDIA: nvidia}
			uuidDevice := func(t api.NVIDIADeviceType, u *legacyUUIDDevice) {
				nvidia.Type = t
				if u.Info != nil {
					nvidia.UUID = u.Info.UUID
				}
				device.Device = api.Device(u.Device)
			}
			switch {
			case d.HAMiGPU != nil:
				uuidDevice(api.NVIDIADeviceTypeGPU, d.HAMiGPU)
				device.Partition = &api.Partition{Type: api.PartitionTypeSoft}
			case d.GPU != nil:
				uuidDevice(api.NVIDIADeviceTypeGPU, d.GPU)
			case d.VFIO != nil:
				uuidDevice(api.NVIDIADeviceTypeVFIO, d.VFIO)
			case d.MIG != nil:
				nvidia.Type = api.NVIDIADeviceTypeMIG
				device.Device = api.Device(d.MIG.Device)
				device.Partition = &api.Partition{Type: api.PartitionTypeHard}
				if m := d.MIG.Concrete; m != nil {
					device.Partition.ParentDevice = m.ParentUUID
					device.Partition.NVIDIA = &api.NVIDIAPartition{ParentMinor: m.ParentMinor, GIID: m.GIID, CIID: m.CIID, MIGUUID: m.MIGUUID}
				}
			}
			claim.Devices = append(claim.Devices, device)
		}
	}
	return claim
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
//
// verifyLegacyChecksums checks the checksums the checkpointmanager stored.
// Each covers the compact JSON of its object with the checksum set to 0; the
// top-level one excludes the separately checksummed v2 section.
func verifyLegacyChecksums(data []byte) error {
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return err
	}
	top, err := legacyMembers(compact.Bytes())
	if err != nil {
		return err
	}
	var v2 json.RawMessage
	outer := top[:0:0]
	for _, m := range top {
		if m.key == "v2" {
			v2 = m.value
			continue
		}
		outer = append(outer, m)
	}
	if err := verifyLegacyChecksum(outer); err != nil {
		return err
	}
	if v2 == nil {
		return nil
	}
	members, err := legacyMembers(v2)
	if err != nil {
		return err
	}
	if err := verifyLegacyChecksum(members); err != nil {
		return fmt.Errorf("v2: %w", err)
	}
	return nil
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
type legacyMember struct {
	key   string
	value json.RawMessage
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
//
// legacyMembers returns the members of a JSON object in file order.
func legacyMembers(object []byte) ([]legacyMember, error) {
	dec := json.NewDecoder(bytes.NewReader(object))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("checkpoint is not a JSON object")
	}
	var members []legacyMember
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		members = append(members, legacyMember{key: tok.(string), value: value})
	}
	return members, nil
}

// Deprecated: legacy kubelet checkpointmanager format, will be removed in a future version.
func verifyLegacyChecksum(members []legacyMember) error {
	var buf bytes.Buffer
	var expected *uint64
	buf.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, _ := json.Marshal(m.key)
		buf.Write(key)
		buf.WriteByte(':')
		if m.key != "checksum" {
			buf.Write(m.value)
			continue
		}
		sum, err := strconv.ParseUint(string(m.value), 10, 64)
		if err != nil {
			return fmt.Errorf("checksum: %w", err)
		}
		expected = &sum
		buf.WriteByte('0')
	}
	buf.WriteByte('}')
	if expected == nil {
		return errors.New("checkpoint has no checksum")
	}
	// FNV-32a over the spew dump, as checkpointmanager/checksum.New does.
	hash := fnv.New32a()
	_, _ = fmt.Fprintf(hash, "%v", dump.ForHash(buf.Bytes())) // hash.Hash.Write never fails
	if actual := uint64(hash.Sum32()); actual != *expected {
		return fmt.Errorf("checkpoint is corrupted: checksum %d, expected %d", actual, *expected)
	}
	return nil
}
