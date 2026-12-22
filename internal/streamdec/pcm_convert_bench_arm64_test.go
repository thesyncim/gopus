//go:build arm64

package streamdec

import "testing"

var pcmBenchPCM16 int16
var pcmBenchPCMOK bool

func BenchmarkPCMUnitBlocks(b *testing.B) {
	const n = 480
	src := make([]float32, n)
	for i := range src {
		src[i] = float32((i*37)%191-95) / 128
	}
	dst := make([]int16, n)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pcmBenchPCMOK = convertFloat32ToInt16Unit(dst, src, n)
	}
	b.StopTimer()
	pcmBenchPCM16 = dst[n-1]
}

func BenchmarkPCMSaturatingBlocks(b *testing.B) {
	const n = 480
	src := make([]float32, n)
	for i := range src {
		src[i] = float32((i*53)%511-255) / 128
	}
	dst := make([]int16, n)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		convertFloat32ToInt16NoSoftClipUnit(dst, src, n)
	}
	b.StopTimer()
	pcmBenchPCM16 = dst[n-1]
}

func BenchmarkPCMSoftClipUnit(b *testing.B) {
	const n = 480
	src := make([]float32, n)
	for i := range src {
		src[i] = float32((i*37)%191-95) / 128
	}
	dst := make([]int16, n)
	mem := make([]float32, 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		SoftClipAndFloat32ToInt16(dst, src, n, 1, mem)
	}
	b.StopTimer()
	pcmBenchPCM16 = dst[n-1]
}
