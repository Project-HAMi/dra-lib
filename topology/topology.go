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

package topology

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"
)

// maxNUMANodes matches the Linux kernel upper bound (MAX_NUMNODES = 1 << 10)
// enforced by k8s.io/dynamic-resource-allocation/deviceattribute.
const maxNUMANodes = 1024

var (
	pciBDFRegexp   = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-9a-f]$`)
	pcieRootRegexp = regexp.MustCompile(`^pci[0-9a-f]{4}:[0-9a-f]{2}$`)
)

// Info holds the vendor-neutral topology and partitioning metadata for a
// single DRA device. Zero-value fields are omitted when publishing attributes.
type Info struct {
	// PCIBusID is the extended PCI BDF address ("dddd:bb:dd.f", lowercase hex).
	// Published as resource.kubernetes.io/pciBusID.
	PCIBusID string
	// PCIeRoot is the PCIe Root Complex ("pci<domain>:<bus>", lowercase hex).
	// Published as resource.kubernetes.io/pcieRoot.
	PCIeRoot string
	// NUMANode is the non-negative physical NUMA node ID. Leave nil when the
	// device has no NUMA affinity (sysfs numa_node = -1).
	// Published as resource.kubernetes.io/numaNode.
	NUMANode *int64

	// FabricDomain is the multi-node high-speed fabric / supernode domain ID.
	// Published as topology.hami.io/fabricDomain.
	FabricDomain string
	// InterconnectDomain is the intra-node high-speed P2P interconnect domain ID
	// (NVSwitch/NVLink, HCCS, MetaXLink, xGMI, etc.). Leave empty for pure PCIe
	// devices with no high-speed interconnect.
	// Published as topology.hami.io/interconnectDomain.
	InterconnectDomain string
	// InterconnectType identifies the interconnect technology (e.g. "nvswitch",
	// "hccs", "metaxlink").
	// Published as topology.hami.io/interconnectType.
	InterconnectType string
	// PCIeSwitch identifies the nearest shared upstream PCIe switch (typically
	// its upstream port BDF). Leave empty when attached directly to a Root Port.
	// Published as topology.hami.io/pcieSwitch.
	PCIeSwitch string
	// PhysicalDevice identifies the underlying physical device for partitioned
	// or virtualized devices.
	// Published as topology.hami.io/physicalDevice.
	PhysicalDevice string
	// PartitionType is the partitioning model: "exclusive", "hard", or "soft".
	// Published as topology.hami.io/partitionType.
	PartitionType PartitionType
}

func normalizePCIBusID(pciBusID string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(pciBusID))
	if normalized == "" {
		return "", errors.New("PCI bus ID cannot be empty")
	}
	if !pciBDFRegexp.MatchString(normalized) {
		return "", fmt.Errorf("invalid PCI bus ID %q: expected extended BDF format dddd:bb:dd.f", pciBusID)
	}
	return normalized, nil
}

// Validate checks that all populated fields conform to Kubernetes DRA
// attribute format and length constraints.
func (i Info) Validate() error {
	if i.PCIBusID != "" {
		if !pciBDFRegexp.MatchString(i.PCIBusID) {
			return fmt.Errorf("invalid %s %q: expected lowercase extended BDF dddd:bb:dd.f", AttrPCIBusID, i.PCIBusID)
		}
	}
	if i.PCIeRoot != "" {
		if !pcieRootRegexp.MatchString(i.PCIeRoot) {
			return fmt.Errorf("invalid %s %q: expected pci<domain>:<bus> (e.g. pci0000:40)", AttrPCIeRoot, i.PCIeRoot)
		}
	}
	if i.NUMANode != nil {
		if *i.NUMANode < 0 {
			return fmt.Errorf("invalid %s %d: devices with no NUMA affinity must omit numaNode", AttrNUMANode, *i.NUMANode)
		}
		if *i.NUMANode >= maxNUMANodes {
			return fmt.Errorf("invalid %s %d: exceeds maximum supported (%d)", AttrNUMANode, *i.NUMANode, maxNUMANodes-1)
		}
	}
	if err := validateStringValue(AttrFabricDomain, i.FabricDomain); err != nil {
		return err
	}
	if err := validateStringValue(AttrInterconnectDomain, i.InterconnectDomain); err != nil {
		return err
	}
	if err := validateStringValue(AttrInterconnectType, i.InterconnectType); err != nil {
		return err
	}
	if err := validateStringValue(AttrPCIeSwitch, i.PCIeSwitch); err != nil {
		return err
	}
	if err := validateStringValue(AttrPhysicalDevice, i.PhysicalDevice); err != nil {
		return err
	}
	if i.PartitionType != "" && !i.PartitionType.Valid() {
		return fmt.Errorf("invalid %s %q: must be one of %q, %q, %q",
			AttrPartitionType, i.PartitionType,
			PartitionTypeExclusive, PartitionTypeHard, PartitionTypeSoft)
	}
	return nil
}

func validateStringValue(name resourcev1.QualifiedName, val string) error {
	if len(val) > resourcev1.DeviceAttributeMaxValueLength {
		return fmt.Errorf("invalid %s %q: length %d exceeds max %d bytes",
			name, val, len(val), resourcev1.DeviceAttributeMaxValueLength)
	}
	return nil
}

// ToAttributes converts Info into a Kubernetes DRA attribute map after
// validating every populated field. Empty/nil fields are omitted.
func (i Info) ToAttributes() (map[resourcev1.QualifiedName]resourcev1.DeviceAttribute, error) {
	if err := i.Validate(); err != nil {
		return nil, err
	}
	attrs := make(map[resourcev1.QualifiedName]resourcev1.DeviceAttribute)
	setString := func(k resourcev1.QualifiedName, v string) {
		if v != "" {
			val := v
			attrs[k] = resourcev1.DeviceAttribute{StringValue: &val}
		}
	}
	setString(AttrPCIBusID, i.PCIBusID)
	setString(AttrPCIeRoot, i.PCIeRoot)
	if i.NUMANode != nil {
		n := *i.NUMANode
		attrs[AttrNUMANode] = resourcev1.DeviceAttribute{IntValue: &n}
	}
	setString(AttrFabricDomain, i.FabricDomain)
	setString(AttrInterconnectDomain, i.InterconnectDomain)
	setString(AttrInterconnectType, i.InterconnectType)
	setString(AttrPCIeSwitch, i.PCIeSwitch)
	setString(AttrPhysicalDevice, i.PhysicalDevice)
	if i.PartitionType != "" {
		t := string(i.PartitionType)
		attrs[AttrPartitionType] = resourcev1.DeviceAttribute{StringValue: &t}
	}
	return attrs, nil
}

// ApplyTo validates Info and merges its attributes into device.Attributes,
// preserving all existing vendor-specific attributes on the device.
func (i Info) ApplyTo(device *resourcev1.Device) error {
	if device == nil {
		return errors.New("device must not be nil")
	}
	attrs, err := i.ToAttributes()
	if err != nil {
		return err
	}
	if len(attrs) == 0 {
		return nil
	}
	if device.Attributes == nil {
		device.Attributes = make(map[resourcev1.QualifiedName]resourcev1.DeviceAttribute, len(attrs))
	}
	for k, v := range attrs {
		device.Attributes[k] = v
	}
	return nil
}

// FromAttributes extracts and validates standard topology Info from a DRA
// device attribute map. Unrelated vendor attributes are ignored.
func FromAttributes(attrs map[resourcev1.QualifiedName]resourcev1.DeviceAttribute) (Info, error) {
	var info Info
	var err error

	if info.PCIBusID, err = readStringAttr(attrs, AttrPCIBusID); err != nil {
		return Info{}, err
	}
	if info.PCIeRoot, err = readStringAttr(attrs, AttrPCIeRoot); err != nil {
		return Info{}, err
	}
	if attr, ok := attrs[AttrNUMANode]; ok {
		if attr.IntValue == nil {
			return Info{}, fmt.Errorf("attribute %s must have an int value", AttrNUMANode)
		}
		v := *attr.IntValue
		info.NUMANode = &v
	}
	if info.FabricDomain, err = readStringAttr(attrs, AttrFabricDomain); err != nil {
		return Info{}, err
	}
	if info.InterconnectDomain, err = readStringAttr(attrs, AttrInterconnectDomain); err != nil {
		return Info{}, err
	}
	if info.InterconnectType, err = readStringAttr(attrs, AttrInterconnectType); err != nil {
		return Info{}, err
	}
	if info.PCIeSwitch, err = readStringAttr(attrs, AttrPCIeSwitch); err != nil {
		return Info{}, err
	}
	if info.PhysicalDevice, err = readStringAttr(attrs, AttrPhysicalDevice); err != nil {
		return Info{}, err
	}
	pt, err := readStringAttr(attrs, AttrPartitionType)
	if err != nil {
		return Info{}, err
	}
	info.PartitionType = PartitionType(pt)

	if err := info.Validate(); err != nil {
		return Info{}, err
	}
	return info, nil
}

// ValidateAttributes validates all topology.hami.io/* and
// resource.kubernetes.io/* key names (catching invalid identifiers such as
// hyphenated names) and validates all known topology attribute values in attrs.
func ValidateAttributes(attrs map[resourcev1.QualifiedName]resourcev1.DeviceAttribute) error {
	for k := range attrs {
		s := string(k)
		if strings.HasPrefix(s, Prefix) || strings.HasPrefix(s, StandardPrefix) {
			if err := ValidateFullyQualifiedName(resourcev1.FullyQualifiedName(k)); err != nil {
				return err
			}
		}
	}
	_, err := FromAttributes(attrs)
	return err
}

func readStringAttr(attrs map[resourcev1.QualifiedName]resourcev1.DeviceAttribute, key resourcev1.QualifiedName) (string, error) {
	attr, ok := attrs[key]
	if !ok {
		return "", nil
	}
	if attr.StringValue == nil {
		return "", fmt.Errorf("attribute %s must have a string value", key)
	}
	if *attr.StringValue == "" {
		return "", fmt.Errorf("attribute %s must not be empty; omit the attribute instead", key)
	}
	return *attr.StringValue, nil
}
