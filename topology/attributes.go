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
	"fmt"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	// StandardDomain is the Kubernetes upstream standard device attribute domain.
	StandardDomain = "resource.kubernetes.io"

	// StandardPrefix is the prefix for Kubernetes standard device attributes.
	StandardPrefix = StandardDomain + "/"

	// DefaultDomain is the default vendor-neutral topology attribute domain.
	DefaultDomain = "topology.hami.io"

	// Domain is an alias for DefaultDomain.
	Domain = DefaultDomain

	// Prefix is the prefix for the default topology attribute domain.
	Prefix = DefaultDomain + "/"
)

// Attribute identifier suffixes (C identifiers, camelCase, <= 32 chars).
const (
	idFabricDomain       = "fabricDomain"
	idInterconnectDomain = "interconnectDomain"
	idInterconnectType   = "interconnectType"
	idPCIeSwitch         = "pcieSwitch"
	idPhysicalDevice     = "physicalDevice"
	idPartitionType      = "partitionType"
)

// Kubernetes upstream standard device attributes (resource.kubernetes.io/*).
// Names and value semantics match k8s.io/dynamic-resource-allocation/deviceattribute.
const (
	// AttrPCIeRoot identifies the PCIe Root Complex of a PCIe device.
	// Value type: string in the format "pci<domain>:<bus>" (e.g. "pci0000:40").
	AttrPCIeRoot resourcev1.QualifiedName = StandardPrefix + "pcieRoot"

	// AttrPCIBusID identifies the PCI Bus address of a PCI device.
	// Value type: string in extended BDF notation "dddd:bb:dd.f" (e.g. "0000:41:00.0").
	AttrPCIBusID resourcev1.QualifiedName = StandardPrefix + "pciBusID"

	// AttrNUMANode identifies the physical NUMA node of a device.
	// Value type: non-negative int64. Devices with no NUMA affinity (sysfs
	// numa_node = -1) MUST omit this attribute so they do not spuriously match
	// each other under MatchAttribute.
	AttrNUMANode resourcev1.QualifiedName = StandardPrefix + "numaNode"
)

// Default vendor-neutral topology attributes (topology.hami.io/*).
// All identifiers are C identifiers (camelCase, <= 32 chars) per Kubernetes
// DRA QualifiedName validation and CEL field-access rules.
const (
	// AttrFabricDomain identifies a multi-node high-speed accelerator fabric or
	// supernode domain (e.g. NVIDIA NVL72 Clique / Fabric ID, Ascend supernode
	// HCCS/UB domain). Omit when the device is not part of a multi-node fabric.
	// Value type: string (<= 64 bytes).
	AttrFabricDomain resourcev1.QualifiedName = Prefix + idFabricDomain

	// AttrInterconnectDomain identifies an intra-node peer-to-peer high-speed
	// interconnect domain (e.g. NVSwitch domain / NVLink island, Ascend HCCS
	// domain, MetaX MetaXLink domain, AMD xGMI domain).
	//
	// Devices within the same interconnectDomain support direct high-speed P2P
	// collective communication without traversing host memory. Pure PCIe devices
	// without a high-speed interconnect MUST omit this attribute rather than
	// publishing a placeholder such as "none".
	// Value type: string (<= 64 bytes).
	AttrInterconnectDomain resourcev1.QualifiedName = Prefix + idInterconnectDomain

	// AttrInterconnectType identifies the high-speed interconnect technology
	// (e.g. "nvswitch", "nvlink", "hccs", "metaxlink", "xgmi"). Optional;
	// primarily used by CEL selectors to filter by interconnect technology.
	// Value type: string (<= 64 bytes).
	AttrInterconnectType resourcev1.QualifiedName = Prefix + idInterconnectType

	// AttrPCIeSwitch identifies the nearest upstream PCIe switch shared by
	// peer devices under the same PCIe Root Complex (typically the switch
	// upstream port BDF, e.g. "0000:41:00.0"). Devices attached directly to a
	// CPU Root Port without an intervening PCIe switch MUST omit this attribute.
	// Value type: string (<= 64 bytes).
	AttrPCIeSwitch resourcev1.QualifiedName = Prefix + idPCIeSwitch

	// AttrPhysicalDevice identifies the underlying physical device (for example
	// the parent GPU UUID or PCI BDF) that backs a partitioned or virtualized
	// device. Allows co-locating or spreading partitions across physical cards.
	// Value type: string (<= 64 bytes).
	AttrPhysicalDevice resourcev1.QualifiedName = Prefix + idPhysicalDevice

	// AttrPartitionType describes how the device is partitioned or isolated.
	// Value type: string, one of PartitionTypeExclusive ("exclusive"),
	// PartitionTypeHard ("hard"), or PartitionTypeSoft ("soft").
	AttrPartitionType resourcev1.QualifiedName = Prefix + idPartitionType
)

// Common values for AttrInterconnectType. Drivers may also use other non-empty
// strings <= 64 bytes for emerging interconnect fabrics.
const (
	InterconnectNVSwitch  = "nvswitch"
	InterconnectNVLink    = "nvlink"
	InterconnectHCCS      = "hccs"
	InterconnectMetaXLink = "metaxlink"
	InterconnectXGMI      = "xgmi"
	InterconnectICI       = "ici"
	InterconnectRoCE      = "roce"
)

// PartitionType describes the isolation/partitioning model of a DRA device.
// It aligns with the soft/hard PartitionType taxonomy in api/checkpoint/v1
// (as distinct from api/checkpoint/v1.PartitionMode, which represents
// node-level hardware partitioning modes such as compute/memory/mig).
type PartitionType string

const (
	// PartitionTypeExclusive represents a whole, unpartitioned physical device.
	PartitionTypeExclusive PartitionType = "exclusive"
	// PartitionTypeHard represents a hardware-enforced partition (NVIDIA MIG,
	// Ascend vNPU, AMD compute/memory partition, MetaX hardware partition).
	PartitionTypeHard PartitionType = "hard"
	// PartitionTypeSoft represents a software-enforced share (such as HAMi vGPU
	// memory and core limits).
	PartitionTypeSoft PartitionType = "soft"
)

// Valid reports whether t is a recognized PartitionType value.
func (t PartitionType) Valid() bool {
	switch t {
	case PartitionTypeExclusive, PartitionTypeHard, PartitionTypeSoft:
		return true
	default:
		return false
	}
}

// Schema binds the vendor-neutral topology attribute set to a chosen DNS
// subdomain (for example "topology.hami.io" or "topology.example.com").
// Kubernetes standard attributes (resource.kubernetes.io/*) are always kept
// under StandardDomain regardless of the Schema's domain.
type Schema struct {
	domain string
	prefix string
}

var defaultSchema = Schema{
	domain: DefaultDomain,
	prefix: Prefix,
}

// DefaultSchema returns the Schema bound to DefaultDomain ("topology.hami.io").
func DefaultSchema() Schema {
	return defaultSchema
}

// NewSchema creates a Schema bound to a custom DNS subdomain so drivers and
// orchestrators outside the HAMi namespace can reuse the same topology model.
func NewSchema(domain string) (Schema, error) {
	if domain == "" {
		return Schema{}, fmt.Errorf("topology schema domain must not be empty")
	}
	if len(domain) > resourcev1.DeviceMaxDomainLength {
		return Schema{}, fmt.Errorf("invalid topology schema domain %q: length %d exceeds max %d", domain, len(domain), resourcev1.DeviceMaxDomainLength)
	}
	if errs := validation.IsDNS1123Subdomain(domain); len(errs) > 0 {
		return Schema{}, fmt.Errorf("invalid topology schema domain %q: %s", domain, strings.Join(errs, "; "))
	}
	return Schema{
		domain: domain,
		prefix: domain + "/",
	}, nil
}

func (s Schema) resolved() Schema {
	if s.domain == "" {
		return defaultSchema
	}
	return s
}

// Domain returns the DNS subdomain of this Schema.
func (s Schema) Domain() string { return s.resolved().domain }

// FabricDomain returns "<domain>/fabricDomain".
func (s Schema) FabricDomain() resourcev1.QualifiedName {
	return resourcev1.QualifiedName(s.resolved().prefix + idFabricDomain)
}

// InterconnectDomain returns "<domain>/interconnectDomain".
func (s Schema) InterconnectDomain() resourcev1.QualifiedName {
	return resourcev1.QualifiedName(s.resolved().prefix + idInterconnectDomain)
}

// InterconnectType returns "<domain>/interconnectType".
func (s Schema) InterconnectType() resourcev1.QualifiedName {
	return resourcev1.QualifiedName(s.resolved().prefix + idInterconnectType)
}

// PCIeSwitch returns "<domain>/pcieSwitch".
func (s Schema) PCIeSwitch() resourcev1.QualifiedName {
	return resourcev1.QualifiedName(s.resolved().prefix + idPCIeSwitch)
}

// PhysicalDevice returns "<domain>/physicalDevice".
func (s Schema) PhysicalDevice() resourcev1.QualifiedName {
	return resourcev1.QualifiedName(s.resolved().prefix + idPhysicalDevice)
}

// PartitionType returns "<domain>/partitionType".
func (s Schema) PartitionType() resourcev1.QualifiedName {
	return resourcev1.QualifiedName(s.resolved().prefix + idPartitionType)
}

// FullyQualified converts a QualifiedName to a FullyQualifiedName for use in
// DeviceConstraint.MatchAttribute. It panics if name is not a valid
// fully-qualified DRA attribute name (<dns-subdomain>/<c-identifier>).
func FullyQualified(name resourcev1.QualifiedName) resourcev1.FullyQualifiedName {
	fqn := resourcev1.FullyQualifiedName(name)
	if err := ValidateFullyQualifiedName(fqn); err != nil {
		panic(fmt.Sprintf("topology: %v", err))
	}
	return fqn
}

// ValidateFullyQualifiedName checks that name complies with Kubernetes DRA
// FullyQualifiedName validation: "<dns-subdomain>/<c-identifier>" where the
// domain is <= 63 chars and the identifier is <= 32 chars.
func ValidateFullyQualifiedName(name resourcev1.FullyQualifiedName) error {
	s := string(name)
	parts := strings.SplitN(s, "/", 3)
	if len(parts) != 2 {
		return fmt.Errorf("invalid fully-qualified attribute name %q: must be <domain>/<name>", s)
	}
	domain, id := parts[0], parts[1]
	if domain == "" {
		return fmt.Errorf("invalid fully-qualified attribute name %q: domain must not be empty", s)
	}
	if len(domain) > resourcev1.DeviceMaxDomainLength {
		return fmt.Errorf("invalid attribute domain %q: length %d exceeds max %d", domain, len(domain), resourcev1.DeviceMaxDomainLength)
	}
	if errs := validation.IsDNS1123Subdomain(domain); len(errs) > 0 {
		return fmt.Errorf("invalid attribute domain %q: %s", domain, strings.Join(errs, "; "))
	}
	if id == "" {
		return fmt.Errorf("invalid fully-qualified attribute name %q: identifier must not be empty", s)
	}
	if len(id) > resourcev1.DeviceMaxIDLength {
		return fmt.Errorf("invalid attribute identifier %q: length %d exceeds max %d", id, len(id), resourcev1.DeviceMaxIDLength)
	}
	if errs := validation.IsCIdentifier(id); len(errs) > 0 {
		return fmt.Errorf("invalid attribute identifier %q: %s", id, strings.Join(errs, "; "))
	}
	return nil
}
