package facemodel

import "testing"

func TestUse(t *testing.T) {
	t.Cleanup(func() { _ = Use(AuraFace) })
	if got := EmbeddingType(); got != "FACE_AURAFACE_512" {
		t.Fatalf("default %q, want FACE_AURAFACE_512", got)
	}
	if err := Use(ArcFace); err != nil {
		t.Fatal(err)
	}
	if EmbeddingType() != "FACE_ARCFACE_512" || ModelVersion() != "insightface:buffalo_l" || Current().Kind != ArcFace {
		t.Fatalf("arcface: %+v", Current())
	}
	if err := Use("facenet"); err == nil {
		t.Fatal("an unknown recognizer was taken")
	}
	if Current().Kind != ArcFace {
		t.Fatalf("a refused recognizer changed the current one: %+v", Current())
	}
	if err := Use(""); err != nil || Current().Kind != AuraFace {
		t.Fatalf("\"\" is AuraFace: %+v, %v", Current(), err)
	}
}
