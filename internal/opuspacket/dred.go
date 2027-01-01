//go:build gopus_dred || gopus_osce

package opuspacket

import internaldred "github.com/thesyncim/gopus/internal/dred"

// FindDREDPayload mirrors libopus dred_find_payload(): it scans packet
// extensions for the temporary DRED extension and returns the payload with the
// experimental prefix stripped. frameOffset is reported in 2.5 ms units.
func FindDREDPayload(packet []byte) (payload []byte, frameOffset int, ok bool, err error) {
	var p Packet
	if _, err := p.Parse(packet, false); err != nil {
		return nil, 0, false, err
	}
	return p.FindDREDPayload()
}

// FindDREDPayload is FindDREDPayload for a parsed packet.
func (p *Packet) FindDREDPayload() (payload []byte, frameOffset int, ok bool, err error) {
	if len(p.Padding) == 0 {
		return nil, 0, false, nil
	}

	var iter ExtensionIterator
	iter.Init(p.Padding, p.FrameCount)

	for {
		var ext Extension
		ok, err = iter.Next(&ext)
		if err != nil || !ok {
			return nil, 0, ok, err
		}
		if ext.ID != internaldred.ExtensionID {
			continue
		}
		if !internaldred.ValidExperimentalPayload(ext.Data) {
			continue
		}
		return ext.Data[internaldred.ExperimentalHeaderBytes:], ext.Frame * p.TOC.FrameSize / 120, true, nil
	}
}
