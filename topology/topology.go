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
	// Published as <domain>/fabricDomain.
	FabricDomain string
	// InterconnectDomain is the intra-node high-speed P2P interconnect domain ID
	// (NVSwitch/NVLink, HCCS, MetaXLink, xGMI, etc.). Leave empty for pure PCIe
	// devices with no high-speed interconnect.
	// Published as <domain>/interconnectDomain.
	InterconnectDomain string
	// InterconnectType identifies the interconnect technology (e.g. "nvswitch",
	// "hccs", "metaxlink").
	// Published as <domain>/interconnectType.
	InterconnectType string
	// PCIeSwitch identifies the nearest shared upstream PCIe switch (typically
	// its upstream port BDF). Leave empty when attached directly to a Root Port.
	// Published as <domain>/pcieSwitch.
	PCIeSwitch string
	// PhysicalDevice identifies the underlying physical device for partitioned
	// or virtualized devices.
	// Published as <domain>/physicalDevice.
	PhysicalDevice string
	// PartitionType is the partitioning model: "exclusive", "hard", or "soft".
	// Published as <domain>/partitionType.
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
	return defaultSchema.validateInfo(i)
}

func (s Schema) validateInfo(i Info) error {
	s = s.resolved()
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
	if err := validateStringValue(s.FabricDomain(), i.FabricDomain); err != nil {
		return err
	}
	if err := validateStringValue(s.InterconnectDomain(), i.InterconnectDomain); err != nil {
		return err
	}
	if err := validateStringValue(s.InterconnectType(), i.InterconnectType); err != nil {
		return err
	}
	if err := validateStringValue(s.PCIeSwitch(), i.PCIeSwitch); err != nil {
		return err
	}
	if err := validateStringValue(s.PhysicalDevice(), i.PhysicalDevice); err != nil {
		return err
	}
	if i.PartitionType != "" && !i.PartitionType.Valid() {
		return fmt.Errorf("invalid %s %q: must be one of %q, %q, %q",
			s.PartitionType(), i.PartitionType,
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

// ToAttributes converts info into a Kubernetes DRA attribute map under s's
// domain after validating every populated field. Empty/nil fields are omitted.
func (s Schema) ToAttributes(info Info) (map[resourcev1.QualifiedName]resourcev1.DeviceAttribute, error) {
	s = s.resolved()
	if err := s.validateInfo(info); err != nil {
		return nil, err
	}
	attrs := make(map[resourcev1.QualifiedName]resourcev1.DeviceAttribute)
	setString := func(k resourcev1.QualifiedName, v string) {
		if v != "" {
			val := v
			attrs[k] = resourcev1.DeviceAttribute{StringValue: &val}
		}
	}
	setString(AttrPCIBusID, info.PCIBusID)
	setString(AttrPCIeRoot, info.PCIeRoot)
	if info.NUMANode != nil {
		n := *info.NUMANode
		attrs[AttrNUMANode] = resourcev1.DeviceAttribute{IntValue: &n}
	}
	setString(s.FabricDomain(), info.FabricDomain)
	setString(s.InterconnectDomain(), info.InterconnectDomain)
	setString(s.InterconnectType(), info.InterconnectType)
	setString(s.PCIeSwitch(), info.PCIeSwitch)
	setString(s.PhysicalDevice(), info.PhysicalDevice)
	if info.PartitionType != "" {
		m := string(info.PartitionType)
		attrs[s.PartitionType()] = resourcev1.DeviceAttribute{StringValue: &m}
	}
	return attrs, nil
}

// MergeInto validates info and writes its attributes into dst under s's domain,
// preserving all existing vendor-specific entries in dst.
func (s Schema) MergeInto(dst map[resourcev1.QualifiedName]resourcev1.DeviceAttribute, info Info) error {
	if dst == nil {
		return errors.New("destination attributes map must not be nil")
	}
	attrs, err := s.ToAttributes(info)
	if err != nil {
		return err
	}
	for k, v := range attrs {
		dst[k] = v
	}
	return nil
}

// ApplyTo validates info and merges its attributes into device.Attributes under
// s's domain, preserving all existing vendor-specific attributes on the device.
func (s Schema) ApplyTo(device *resourcev1.Device, info Info) error {
	if device == nil {
		return errors.New("device must not be nil")
	}
	attrs, err := s.ToAttributes(info)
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

// FromAttributes extracts and validates topology Info from a DRA device
// attribute map using s's domain. Unrelated vendor attributes are ignored.
func (s Schema) FromAttributes(attrs map[resourcev1.QualifiedName]resourcev1.DeviceAttribute) (Info, error) {
	s = s.resolved()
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
	if info.FabricDomain, err = readStringAttr(attrs, s.FabricDomain()); err != nil {
		return Info{}, err
	}
	if info.InterconnectDomain, err = readStringAttr(attrs, s.InterconnectDomain()); err != nil {
		return Info{}, err
	}
	if info.InterconnectType, err = readStringAttr(attrs, s.InterconnectType()); err != nil {
		return Info{}, err
	}
	if info.PCIeSwitch, err = readStringAttr(attrs, s.PCIeSwitch()); err != nil {
		return Info{}, err
	}
	if info.PhysicalDevice, err = readStringAttr(attrs, s.PhysicalDevice()); err != nil {
		return Info{}, err
	}
	pt, err := readStringAttr(attrs, s.PartitionType())
	if err != nil {
		return Info{}, err
	}
	info.PartitionType = PartitionType(pt)

	if err := s.validateInfo(info); err != nil {
		return Info{}, err
	}
	return info, nil
}

// ValidateAttributes validates all keys under s's domain (catching invalid
// identifiers such as hyphenated names) and all known resource.kubernetes.io/*
// topology keys in attrs.
func (s Schema) ValidateAttributes(attrs map[resourcev1.QualifiedName]resourcev1.DeviceAttribute) error {
	s = s.resolved()
	for k := range attrs {
		ks := string(k)
		if strings.HasPrefix(ks, s.prefix) || strings.HasPrefix(ks, StandardPrefix) {
			if err := ValidateFullyQualifiedName(resourcev1.FullyQualifiedName(k)); err != nil {
				return err
			}
		}
	}
	_, err := s.FromAttributes(attrs)
	return err
}

// ToAttributes converts Info into a Kubernetes DRA attribute map under
// DefaultDomain ("topology.hami.io").
func (i Info) ToAttributes() (map[resourcev1.QualifiedName]resourcev1.DeviceAttribute, error) {
	return defaultSchema.ToAttributes(i)
}

// MergeInto validates Info and merges its attributes into dst under
// DefaultDomain ("topology.hami.io"), preserving existing entries.
func (i Info) MergeInto(dst map[resourcev1.QualifiedName]resourcev1.DeviceAttribute) error {
	return defaultSchema.MergeInto(dst, i)
}

// ApplyTo validates Info and merges its attributes into device.Attributes under
// DefaultDomain ("topology.hami.io"), preserving existing vendor attributes.
func (i Info) ApplyTo(device *resourcev1.Device) error {
	return defaultSchema.ApplyTo(device, i)
}

// FromAttributes extracts and validates topology Info from attrs under
// DefaultDomain ("topology.hami.io").
func FromAttributes(attrs map[resourcev1.QualifiedName]resourcev1.DeviceAttribute) (Info, error) {
	return defaultSchema.FromAttributes(attrs)
}

// ValidateAttributes validates all topology.hami.io/* keys and known
// resource.kubernetes.io/* topology keys in attrs.
func ValidateAttributes(attrs map[resourcev1.QualifiedName]resourcev1.DeviceAttribute) error {
	return defaultSchema.ValidateAttributes(attrs)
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
