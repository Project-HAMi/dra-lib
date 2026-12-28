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
	"strconv"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation"
)

// AffinityTier defines one level in a prioritized topology fallback chain.
type AffinityTier struct {
	// Name is the subrequest name suffix (must be a valid DNS label, e.g.
	// "interconnect", "pcie-switch", "pcie-root", "numa", "any").
	Name string
	// MatchAttribute is the fully-qualified topology attribute that all
	// allocated devices in this tier must share. Leave empty for a best-effort
	// fallback tier with no topology co-location constraint.
	MatchAttribute resourcev1.FullyQualifiedName
}

// DefaultAffinityTiers returns the standard vendor-neutral multi-card affinity
// fallback hierarchy for s's domain from fastest to broadest:
//
//  1. <domain>/interconnectDomain     (NVSwitch/NVLink, HCCS, MetaXLink, xGMI)
//  2. <domain>/pcieSwitch             (same PCIe switch P2P)
//  3. resource.kubernetes.io/pcieRoot (same PCIe Root Complex)
//  4. resource.kubernetes.io/numaNode (same NUMA node)
//
// Pass includeUnconstrained=true to append a final fallback tier without any
// MatchAttribute constraint so workloads can still schedule across topologies.
func (s Schema) DefaultAffinityTiers(includeUnconstrained bool) []AffinityTier {
	s = s.resolved()
	tiers := []AffinityTier{
		{Name: "interconnect", MatchAttribute: FullyQualified(s.InterconnectDomain())},
		{Name: "pcie-switch", MatchAttribute: FullyQualified(s.PCIeSwitch())},
		{Name: "pcie-root", MatchAttribute: FullyQualified(AttrPCIeRoot)},
		{Name: "numa", MatchAttribute: FullyQualified(AttrNUMANode)},
	}
	if includeUnconstrained {
		tiers = append(tiers, AffinityTier{Name: "any"})
	}
	return tiers
}

// DefaultAffinityTiers returns DefaultSchema().DefaultAffinityTiers(includeUnconstrained).
func DefaultAffinityTiers(includeUnconstrained bool) []AffinityTier {
	return defaultSchema.DefaultAffinityTiers(includeUnconstrained)
}

// MatchConstraint builds a DRA DeviceConstraint requiring all devices in the
// listed requests (or all requests in the claim when requests is empty) to
// share the same value for attr.
func MatchConstraint(attr resourcev1.FullyQualifiedName, requests ...string) resourcev1.DeviceConstraint {
	a := attr
	return resourcev1.DeviceConstraint{
		Requests:       append([]string(nil), requests...),
		MatchAttribute: &a,
	}
}

// LayeredRequest builds a single DRA DeviceRequest using FirstAvailable
// subrequests paired with per-subrequest MatchAttribute constraints.
//
// This lets an inference orchestrator (such as LWS or llm-d) express one
// vendor-neutral multi-GPU request that prefers NVLink/HCCS/MetaXLink
// co-location and automatically degrades to PCIe switch, PCIe root, or NUMA
// affinity on pure-PCIe nodes.
//
// base provides the shared DeviceClassName, Selectors, AllocationMode, Count,
// Tolerations, and Capacity for every tier; its Name is ignored because each
// tier's Name is used for the subrequest.
func LayeredRequest(requestName string, base resourcev1.DeviceSubRequest, tiers []AffinityTier) (resourcev1.DeviceRequest, []resourcev1.DeviceConstraint, error) {
	if requestName == "" {
		return resourcev1.DeviceRequest{}, nil, fmt.Errorf("requestName must not be empty")
	}
	if errs := validation.IsDNS1123Label(requestName); len(errs) > 0 {
		return resourcev1.DeviceRequest{}, nil, fmt.Errorf("invalid requestName %q: %s", requestName, strings.Join(errs, "; "))
	}
	if len(tiers) == 0 {
		return resourcev1.DeviceRequest{}, nil, fmt.Errorf("tiers must not be empty")
	}
	if len(tiers) > resourcev1.FirstAvailableDeviceRequestMaxSize {
		return resourcev1.DeviceRequest{}, nil, fmt.Errorf("tiers count %d exceeds FirstAvailable max %d", len(tiers), resourcev1.FirstAvailableDeviceRequestMaxSize)
	}

	seen := sets.New[string]()
	subReqs := make([]resourcev1.DeviceSubRequest, 0, len(tiers))
	constraints := make([]resourcev1.DeviceConstraint, 0, len(tiers))

	for _, tier := range tiers {
		if tier.Name == "" {
			return resourcev1.DeviceRequest{}, nil, fmt.Errorf("affinity tier name must not be empty")
		}
		if errs := validation.IsDNS1123Label(tier.Name); len(errs) > 0 {
			return resourcev1.DeviceRequest{}, nil, fmt.Errorf("invalid affinity tier name %q: %s", tier.Name, strings.Join(errs, "; "))
		}
		if seen.Has(tier.Name) {
			return resourcev1.DeviceRequest{}, nil, fmt.Errorf("duplicate affinity tier name %q", tier.Name)
		}
		seen.Insert(tier.Name)

		if tier.MatchAttribute != "" {
			if err := ValidateFullyQualifiedName(tier.MatchAttribute); err != nil {
				return resourcev1.DeviceRequest{}, nil, fmt.Errorf("tier %q: %w", tier.Name, err)
			}
			constraints = append(constraints, MatchConstraint(tier.MatchAttribute, requestName+"/"+tier.Name))
		}

		sub := *base.DeepCopy()
		sub.Name = tier.Name
		subReqs = append(subReqs, sub)
	}

	req := resourcev1.DeviceRequest{
		Name:           requestName,
		FirstAvailable: subReqs,
	}
	return req, constraints, nil
}

// CELSelector wraps a CEL expression into a resourcev1.DeviceSelector.
func CELSelector(expr string) resourcev1.DeviceSelector {
	return resourcev1.DeviceSelector{
		CEL: &resourcev1.CELDeviceSelector{
			Expression: expr,
		},
	}
}

// CELHasAttribute returns a safe CEL predicate checking whether a fully-qualified
// attribute exists on the device. In Kubernetes DRA CEL, looking up an absent
// domain in device.attributes returns an empty map, so checking key membership
// inside device.attributes["<domain>"] is safe across heterogeneous drivers.
func CELHasAttribute(attr resourcev1.QualifiedName) string {
	domain, id := splitQualified(attr)
	return fmt.Sprintf("%s in device.attributes[%s]", strconv.Quote(id), strconv.Quote(domain))
}

// CELHasInterconnect returns a CEL expression matching devices that participate
// in a high-speed intra-node interconnect domain under s's domain.
func (s Schema) CELHasInterconnect() string {
	return CELHasAttribute(s.InterconnectDomain())
}

// CELHasFabric returns a CEL expression matching devices that belong to a
// multi-node high-speed fabric / supernode domain under s's domain.
func (s Schema) CELHasFabric() string {
	return CELHasAttribute(s.FabricDomain())
}

// CELInterconnectTypes returns a CEL expression matching devices whose
// <domain>/interconnectType is one of types.
func (s Schema) CELInterconnectTypes(types ...string) string {
	return celStringIn(s.InterconnectType(), types)
}

// CELPartitionTypes returns a CEL expression matching devices whose
// <domain>/partitionType is one of types.
func (s Schema) CELPartitionTypes(types ...PartitionType) string {
	vals := make([]string, len(types))
	for i, t := range types {
		vals[i] = string(t)
	}
	return celStringIn(s.PartitionType(), vals)
}

// CELHasInterconnect returns DefaultSchema().CELHasInterconnect().
func CELHasInterconnect() string {
	return defaultSchema.CELHasInterconnect()
}

// CELHasFabric returns DefaultSchema().CELHasFabric().
func CELHasFabric() string {
	return defaultSchema.CELHasFabric()
}

// CELInterconnectTypes returns DefaultSchema().CELInterconnectTypes(types...).
func CELInterconnectTypes(types ...string) string {
	return defaultSchema.CELInterconnectTypes(types...)
}

// CELPartitionTypes returns DefaultSchema().CELPartitionTypes(types...).
func CELPartitionTypes(types ...PartitionType) string {
	return defaultSchema.CELPartitionTypes(types...)
}

func celStringIn(attr resourcev1.QualifiedName, values []string) string {
	domain, id := splitQualified(attr)
	hasExpr := fmt.Sprintf("%s in device.attributes[%s]", strconv.Quote(id), strconv.Quote(domain))
	if len(values) == 0 {
		return "false"
	}
	if len(values) == 1 {
		return fmt.Sprintf("%s && device.attributes[%s].%s == %s",
			hasExpr, strconv.Quote(domain), id, strconv.Quote(values[0]))
	}
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}
	return fmt.Sprintf("%s && device.attributes[%s].%s in [%s]",
		hasExpr, strconv.Quote(domain), id, strings.Join(quoted, ", "))
}

func splitQualified(attr resourcev1.QualifiedName) (domain, id string) {
	if err := ValidateFullyQualifiedName(resourcev1.FullyQualifiedName(attr)); err != nil {
		panic(fmt.Sprintf("topology: %v", err))
	}
	domain, id, _ = strings.Cut(string(attr), "/")
	return domain, id
}
