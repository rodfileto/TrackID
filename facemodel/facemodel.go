// Package facemodel names the face recognizer the platform's vectors come from (VISION_RECOGNIZER, the model at
// VISION_RECOGNIZER_PATH), and so the embedding type and model version they are stored and matched under. Vectors of
// two recognizers are never compared: each is matched only with its own type. It has no dependencies, so a command
// can know the type without linking the embedding package and its ONNX runtime.
package facemodel

import (
	"fmt"
	"os"
)

// The recognizers, by VISION_RECOGNIZER.
const (
	AuraFace = "auraface" // AuraFace-v1 (glintr100.onnx, Apache-2.0), the default
	ArcFace  = "arcface"  // InsightFace's buffalo_l (w600k_r50.onnx, non-commercial research use only)
)

// Model is a recognizer and what its vectors are stored under.
type Model struct {
	Kind          string
	EmbeddingType string // feature_embeddings.embedding_type
	ModelVersion  string // feature_embeddings.model_version
}

var models = map[string]Model{
	AuraFace: {Kind: AuraFace, EmbeddingType: "FACE_AURAFACE_512", ModelVersion: "auraface:v1"},
	ArcFace:  {Kind: ArcFace, EmbeddingType: "FACE_ARCFACE_512", ModelVersion: "insightface:buffalo_l"},
}

var current = models[AuraFace]

// Of is the recognizer of the given kind; "" is AuraFace.
func Of(kind string) (Model, error) {
	if kind == "" {
		kind = AuraFace
	}
	m, ok := models[kind]
	if !ok {
		return Model{}, fmt.Errorf("the face recognizer must be %q or %q, got %q", AuraFace, ArcFace, kind)
	}
	return m, nil
}

// Use makes the given recognizer the current one. It is called once, at start, before any vector is made.
func Use(kind string) error {
	m, err := Of(kind)
	if err != nil {
		return err
	}
	current = m
	return nil
}

// FromEnv makes VISION_RECOGNIZER's recognizer the current one.
func FromEnv() error {
	if err := Use(os.Getenv("VISION_RECOGNIZER")); err != nil {
		return fmt.Errorf("VISION_RECOGNIZER: %w", err)
	}
	return nil
}

// Current is the recognizer the platform's vectors come from.
func Current() Model { return current }

// EmbeddingType is the current recognizer's feature_embeddings.embedding_type.
func EmbeddingType() string { return current.EmbeddingType }

// ModelVersion is the current recognizer's feature_embeddings.model_version.
func ModelVersion() string { return current.ModelVersion }
