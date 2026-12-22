//go:build gopus_dred || gopus_osce

package streamdec

import "testing"

func TestResetClearsRawSILKHistory(t *testing.T) {
	var scratch Scratch
	if err := scratch.Init(16000, 1, 1920); err != nil {
		t.Fatal(err)
	}
	var d Decoder
	if err := d.Init(Config{SampleRate: 16000, Channels: 1, MaxPacketSamples: 1920, MaxPacketBytes: 1500}, &scratch); err != nil {
		t.Fatal(err)
	}
	for i := range d.rawSILKHistory {
		d.rawSILKHistory[i] = int16(i + 1)
	}
	d.RawSILKHistoryPos, d.RawSILKHistoryFill = 3, 4
	d.PCMHistorySynced, d.directRawCapture = true, true

	d.Reset()
	if d.RawSILKHistoryPos != 0 || d.RawSILKHistoryFill != 0 || d.PCMHistorySynced || d.directRawCapture {
		t.Fatalf("Reset left raw SILK history pos=%d fill=%d synced=%v capture=%v",
			d.RawSILKHistoryPos, d.RawSILKHistoryFill, d.PCMHistorySynced, d.directRawCapture)
	}
	for i, sample := range d.rawSILKHistory {
		if sample != 0 {
			t.Fatalf("Reset left raw SILK history sample %d=%d", i, sample)
		}
	}
}
