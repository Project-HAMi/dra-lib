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

// Package checkpoint reads and writes DRA kubelet plugin checkpoints as
// versioned Kubernetes API objects.
package checkpoint

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/runtime/serializer/json"

	"github.com/fishing-agents/dra-lib/api/checkpoint/install"
	api "github.com/fishing-agents/dra-lib/api/checkpoint/v1"
)

// Options configure a Store.
type Options struct {
	// Group is the API group of the checkpoint, e.g.
	// checkpoint.internal.example.com.
	Group string
	// DriverName is the DRA driver that owns the checkpoint. Reading a
	// checkpoint of another driver fails.
	DriverName string
}

// Store reads and writes the checkpoint file at one path.
type Store struct {
	path       string
	driverName string
	gvk        schema.GroupVersionKind
	decoder    runtime.Decoder
	encoder    runtime.Encoder
}

func NewStore(path string, opts Options) (*Store, error) {
	if opts.Group == "" || opts.DriverName == "" {
		return nil, errors.New("checkpoint store needs a group and a driver name")
	}
	scheme := install.NewScheme(opts.Group)
	// Checkpoints are only read and written by the driver, so strict decoding
	// would catch little; performance is the better trade-off.
	serializerJSON := json.NewSerializerWithOptions(json.DefaultMetaFactory, scheme, scheme,
		json.SerializerOptions{Pretty: false, Strict: false})
	codecs := serializer.NewCodecFactory(scheme)
	versioned := schema.GroupVersion{Group: opts.Group, Version: api.Version}
	return &Store{
		path:       path,
		driverName: opts.DriverName,
		// A file without apiVersion is read as v1.
		gvk:     versioned.WithKind(api.Kind),
		decoder: codecs.UniversalDecoder(versioned),
		encoder: codecs.EncoderForVersion(serializerJSON, versioned),
	}, nil
}

// Read returns the checkpoint. A missing file is an empty checkpoint. A
// checkpoint in the legacy kubelet checkpointmanager format is migrated and
// written back in the current format.
//
// The store keeps no cache: every Read and Update reads the file, so the
// caller only needs to hold its own lock around them.
func (s *Store) Read() (*api.Checkpoint, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return &api.Checkpoint{DriverName: s.driverName}, nil
	}
	if err != nil {
		return nil, err
	}
	if isLegacy(data) {
		return s.migrateLegacy(data)
	}
	checkpoint, err := s.decode(data)
	if err != nil {
		return nil, fmt.Errorf("decode checkpoint %s: %w", s.path, err)
	}
	if checkpoint.DriverName != s.driverName {
		return nil, fmt.Errorf("checkpoint %s has driverName %q, expected %q", s.path, checkpoint.DriverName, s.driverName)
	}
	return checkpoint, nil
}

// decode decodes a checkpoint in the current format. The returned object has no
// TypeMeta; the store sets it when writing.
func (s *Store) decode(data []byte) (*api.Checkpoint, error) {
	checkpoint := new(api.Checkpoint)
	gvk := s.gvk
	if _, _, err := s.decoder.Decode(data, &gvk, checkpoint); err != nil {
		return nil, err
	}
	checkpoint.TypeMeta = metav1.TypeMeta{}
	return checkpoint, nil
}

// Update reads the checkpoint, applies mutate and writes the result once, so a
// driver can record all claims of one kubelet call with one write. Nothing is
// written if mutate returns an error.
func (s *Store) Update(mutate func(*api.Checkpoint) error) error {
	checkpoint, err := s.Read()
	if err != nil {
		return err
	}
	if err := mutate(checkpoint); err != nil {
		return err
	}
	return s.Write(checkpoint)
}

// Write atomically replaces the checkpoint file: it writes a temp file in the
// same directory, syncs it, renames it over the checkpoint and syncs the
// directory. An empty DriverName is set to the store's driver.
func (s *Store) Write(checkpoint *api.Checkpoint) (err error) {
	switch checkpoint.DriverName {
	case "":
		checkpoint.DriverName = s.driverName
	case s.driverName:
	default:
		return fmt.Errorf("checkpoint has driverName %q, expected %q", checkpoint.DriverName, s.driverName)
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, "tmp-checkpoint-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	defer func() {
		if err1 := tmp.Close(); err1 != nil && !errors.Is(err1, fs.ErrClosed) && err == nil {
			err = fmt.Errorf("close temp file: %w", err1)
		}
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := s.encoder.Encode(checkpoint, tmp); err != nil {
		return fmt.Errorf("encode to temp file %s: %w", tmp.Name(), err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmp.Name(), s.path, err)
	}
	// The new content is visible now; an error here means the rename may
	// not survive a power loss.
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("sync directory %s: %w", dir, err)
	}
	return nil
}

// syncDir fsyncs a directory so a rename in it is durable. A variable so
// tests can observe it.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}
