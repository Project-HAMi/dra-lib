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

package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const Version = "v1"

// localSchemeBuilder holds the generated conversion functions, which
// reference it by name.
var localSchemeBuilder runtime.SchemeBuilder

// AddToScheme registers the v1 types under group and their conversions.
func AddToScheme(scheme *runtime.Scheme, group string) error {
	gv := schema.GroupVersion{Group: group, Version: Version}
	scheme.AddKnownTypes(gv, &Checkpoint{})
	metav1.AddToGroupVersion(scheme, gv)
	return localSchemeBuilder.AddToScheme(scheme)
}
