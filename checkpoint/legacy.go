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
// Everything in this file reads that format and goes when support ends.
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

	api "github.com/Project-HAMi/dra-lib/api/checkpoint/v1"
	apiv2 "github.com/Project-HAMi/dra-lib/api/checkpoint/v2"
)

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

type legacyClaim struct {
	CheckpointState string                         `json:"checkpointState"`
	Status          resourcev1.ResourceClaimStatus `json:"status"`
	PreparedDevices []*legacyGroup                 `json:"preparedDevices"`
	Name            string                         `json:"name"`
	Namespace       string                         `json:"namespace"`
	AbortedAt       *metav1.Time                   `json:"abortedAt"`
}

// legacyGroup is the devices of one config of a claim.
type legacyGroup struct {
	Devices []struct {
		HAMiGPU *legacyUUIDDevice   `json:"hami-gpu"`
		GPU     *legacyUUIDDevice   `json:"gpu"`
		VFIO    *legacyUUIDDevice   `json:"vfio"`
		Channel *legacyDomainDevice `json:"channel"`
		Daemon  *legacyDomainDevice `json:"daemon"`
		MIG     *struct {
			Concrete *struct {
				ParentMinor int32  `json:"parentMinor"`
				GIID        int32  `json:"giId"`
				CIID        int32  `json:"ciId"`
				MIGUUID     string `json:"migUUID"`
				ParentUUID  string `json:"parentUUID"`
				// ParentPCIBusID postdates the first NVIDIA checkpoints.
				ParentPCIBusID string `json:"parentPCIBusID"`
			} `json:"concrete"`
			Device legacyDevice `json:"device"`
		} `json:"mig"`
	} `json:"devices"`
	ConfigState struct {
		MPSControlDaemonID string `json:"mpsControlDaemonID"`
		MPSApplied         *bool  `json:"mpsApplied"`
		TimeSliceApplied   *bool  `json:"timeSliceApplied"`
		// Type and ComputeDomain are the ComputeDomain plugin's.
		Type          string
		ComputeDomain string
	} `json:"configState"`
}

type legacyUUIDDevice struct {
	Info *struct {
		UUID     string `json:"uuid"`
		PCIBusID string `json:"pciBusID"`
	} `json:"info"`
	Device legacyDevice `json:"device"`
}

// legacyDomainDevice is a ComputeDomain channel or daemon device.
type legacyDomainDevice struct {
	Info *struct {
		ID int32 `json:"id"`
	} `json:"info"`
	Device legacyDevice `json:"device"`
}

// legacyDevice is k8s.io/dynamic-resource-allocation/kubeletplugin.Device,
// which has no JSON tags.
type legacyDevice struct {
	Requests     []string
	PoolName     string
	DeviceName   string
	CDIDeviceIDs []string
	ShareID      *types.UID
	Metadata     *struct {
		Attributes  map[string]resourcev1.DeviceAttribute
		NetworkData *resourcev1.NetworkDeviceData
	}

	// 25.3.0-rc.2 wrote the kubelet DRA proto message instead.
	RequestNames []string `json:"request_names"`
	Pool         string   `json:"pool_name"`
	Device       string   `json:"device_name"`
	CDIIDs       []string `json:"cdi_device_ids"`
}

func orSlice(a, b []string) []string {
	if len(a) > 0 {
		return a
	}
	return b
}

func (d legacyDevice) toAPI() api.Device {
	device := api.Device{
		Requests:     orSlice(d.Requests, d.RequestNames),
		PoolName:     cmp.Or(d.PoolName, d.Pool),
		DeviceName:   cmp.Or(d.DeviceName, d.Device),
		CDIDeviceIDs: orSlice(d.CDIDeviceIDs, d.CDIIDs),
		ShareID:      d.ShareID,
	}
	if d.Metadata != nil {
		device.Metadata = &api.DeviceMetadata{Attributes: d.Metadata.Attributes, NetworkData: d.Metadata.NetworkData}
	}
	return device
}

func isLegacy(data []byte) bool {
	var probe struct {
		APIVersion string           `json:"apiVersion"`
		Checksum   *json.RawMessage `json:"checksum"`
	}
	return json.Unmarshal(data, &probe) == nil && probe.APIVersion == "" && probe.Checksum != nil
}

// migrateLegacy converts a legacy checkpoint and writes it in the current
// format. The extension's own legacy readers go first; the built-in reader
// converts through v1. A legacy file with a bad checksum is an error and is
// not modified.
func (s *Store[N, C, D]) migrateLegacy(data []byte) (*Checkpoint[N, C, D], error) {
	cp, err := s.readExtensionLegacy(data)
	if err != nil {
		return nil, fmt.Errorf("read legacy checkpoint %s: %w", s.path, err)
	}
	if cp == nil {
		old, err := readLegacy(data)
		if err != nil {
			return nil, fmt.Errorf("read legacy checkpoint %s: %w", s.path, err)
		}
		core, err := s.fromV1(old)
		if err != nil {
			return nil, fmt.Errorf("read legacy checkpoint %s: %w", s.path, err)
		}
		if cp, err = s.typed(core); err != nil {
			return nil, fmt.Errorf("read legacy checkpoint %s: %w", s.path, err)
		}
	}
	if cp.Core == nil {
		cp.Core = &apiv2.Checkpoint{}
	}
	cp.Core.DriverName = s.driverName
	klog.Warningf("Checkpoint %s is in the legacy kubelet checkpointmanager format, which is deprecated and will be removed in a future version; migrating it to %s/%s.", s.path, s.group, apiv2.Version)
	if err := s.Write(cp); err != nil {
		return nil, err
	}
	return cp, nil
}

// readExtensionLegacy tries the extension's legacy readers in order. It
// returns nil if none recognises the data.
func (s *Store[N, C, D]) readExtensionLegacy(data []byte) (*Checkpoint[N, C, D], error) {
	if s.ext == nil {
		return nil, nil
	}
	for _, read := range s.ext.Legacy {
		cp, err := read(data)
		if errors.Is(err, ErrNotThisLayout) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if cp.Claims == nil {
			cp.Claims = map[types.UID]*C{}
		}
		if cp.Devices == nil {
			cp.Devices = map[types.UID][]*D{}
		}
		return cp, nil
	}
	return nil, nil
}

func readLegacy(data []byte) (*api.Checkpoint, error) {
	if err := VerifyLegacyChecksums(data); err != nil {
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

func legacyV1ClaimToAPI(uid string, raw json.RawMessage) (api.PreparedClaim, error) {
	if raw = bytes.TrimSpace(raw); len(raw) > 0 && raw[0] == '{' {
		var claim legacyClaim
		if err := json.Unmarshal(raw, &claim); err != nil {
			return api.PreparedClaim{}, err
		}
		return legacyClaimToAPI(uid, claim, true), nil
	}
	// 25.3.0-rc.2 wrote the claims of the ComputeDomain plugin as lists of
	// device groups.
	var groupProbe []struct {
		Devices json.RawMessage `json:"devices"`
	}
	if err := json.Unmarshal(raw, &groupProbe); err == nil && len(groupProbe) > 0 && groupProbe[0].Devices != nil {
		var groups []*legacyGroup
		if err := json.Unmarshal(raw, &groups); err != nil {
			return api.PreparedClaim{}, err
		}
		claim := api.PreparedClaim{UID: types.UID(uid), State: api.PrepareStateCompleted}
		for _, group := range groups {
			appendLegacyGroup(&claim, group)
		}
		return claim, nil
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
	claim.AbortedAt = c.AbortedAt
	for _, group := range c.PreparedDevices {
		appendLegacyGroup(&claim, group)
	}
	return claim
}

// appendLegacyGroup adds the devices of one NVIDIA config group to the claim.
func appendLegacyGroup(claim *api.PreparedClaim, group *legacyGroup) {
	if group == nil {
		return
	}
	if claim.NVIDIA == nil {
		claim.NVIDIA = &api.NVIDIAClaim{}
	}
	index := int32(len(claim.NVIDIA.Groups))
	claim.NVIDIA.Groups = append(claim.NVIDIA.Groups, api.NVIDIADeviceGroup{
		MPSControlDaemonID: group.ConfigState.MPSControlDaemonID,
		MPSApplied:         group.ConfigState.MPSApplied,
		TimeSliceApplied:   group.ConfigState.TimeSliceApplied,
		Type:               api.NVIDIADeviceType(group.ConfigState.Type),
		ComputeDomain:      group.ConfigState.ComputeDomain,
	})
	for _, d := range group.Devices {
		nvidia := &api.NVIDIADevice{Group: index}
		device := api.PreparedDevice{NVIDIA: nvidia}
		uuidDevice := func(t api.NVIDIADeviceType, u *legacyUUIDDevice) {
			nvidia.Type = t
			if u.Info != nil {
				nvidia.UUID = u.Info.UUID
				nvidia.PCIBusID = u.Info.PCIBusID
			}
			device.Device = u.Device.toAPI()
		}
		domainDevice := func(t api.NVIDIADeviceType, c *legacyDomainDevice) {
			nvidia.Type = t
			if c.Info != nil {
				nvidia.ID = &c.Info.ID
			}
			device.Device = c.Device.toAPI()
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
			device.Device = d.MIG.Device.toAPI()
			device.Partition = &api.Partition{Type: api.PartitionTypeHard}
			if m := d.MIG.Concrete; m != nil {
				device.Partition.ParentDevice = m.ParentUUID
				device.Partition.NVIDIA = &api.NVIDIAPartition{ParentMinor: m.ParentMinor, GIID: m.GIID, CIID: m.CIID, MIGUUID: m.MIGUUID, ParentPCIBusID: m.ParentPCIBusID}
			}
		case d.Channel != nil:
			domainDevice(api.NVIDIADeviceTypeChannel, d.Channel)
		case d.Daemon != nil:
			domainDevice(api.NVIDIADeviceTypeDaemon, d.Daemon)
		}
		claim.Devices = append(claim.Devices, device)
	}
}

// VerifyLegacyChecksums checks the checksums the kubelet checkpointmanager
// stored in a legacy checkpoint. Each covers the compact JSON of its object
// with the checksum set to 0; the top-level one excludes the separately
// checksummed v2 section. Extension.Legacy readers call it before trusting
// the data.
func VerifyLegacyChecksums(data []byte) error {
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

type legacyMember struct {
	key   string
	value json.RawMessage
}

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
