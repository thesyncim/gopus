package multistream

import "github.com/thesyncim/gopus/internal/opuspacket"

type packetExtensionData = opuspacket.Extension

const (
	maxPacketExtensionFrames = opuspacket.MaxFrames
	qextPacketExtensionID    = opuspacket.QEXTExtensionID
)

// packetExtensionIterator walks a padding region's extensions and reports
// malformed ones as ErrInvalidPacket.
type packetExtensionIterator struct {
	iter opuspacket.ExtensionIterator
}

func initPacketExtensionIterator(it *packetExtensionIterator, data []byte, nbFrames int) {
	it.iter.Init(data, nbFrames)
}

func (it *packetExtensionIterator) next(ext *packetExtensionData) (bool, error) {
	ok, err := it.iter.Next(ext)
	if err != nil {
		return false, ErrInvalidPacket
	}
	return ok, nil
}
