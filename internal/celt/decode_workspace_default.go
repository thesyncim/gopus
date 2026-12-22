//go:build !gopus_qext

package celt

type decodeWorkspaceQEXT struct{}

func (*DecodeWorkspace) qextScratch() *qextDecodeScratch { return nil }

func (*DecodeWorkspace) carveQEXT(decodeGeometry, []float32) {}

func qextFloatScratchLen(decodeGeometry) int { return 0 }
