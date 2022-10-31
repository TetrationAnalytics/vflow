package error

import (
	"errors"
	"fmt"

	"github.com/EdgeCast/vflow/reader"
)

// ErrInvalidSetID is returned when the set id is 0.
var ErrInvalidSetID = errors.New("failed to decodeSet / invalid setID")

// ErrNoFieldsDecoded is returned when no field was decoded from the data.
var ErrNoFieldsDecoded = errors.New("no field decoded from data")

// ErrReaderNotEnoughBytes is an alias to reader.ErrReaderNotEnoughBytes
// so that all errors are exported in one place.
var ErrReaderNotEnoughBytes = reader.ErrReaderNotEnoughBytes

var _ error = &InvalidProtocolVersionError{}

// InvalidProtocolVersionError indicates the received version is invalid.
type InvalidProtocolVersionError struct {
	// Expected is the expected version.
	Expected uint16
	// Received is the received version.
	Received uint16
	// Protocol is the protocol name.
	Protocol string
}

// Error implements error.
func (e *InvalidProtocolVersionError) Error() string {
	return fmt.Sprintf("invalid %s version (expected: %d) (received: %d)",
		e.Protocol, e.Expected, e.Received)
}

// UnknownTemplateError indicates the template for the data packet is missing.
type UnknownTemplateError struct {
	// Protocol is the protocol name.
	Protocol string
	// SrcAgentID is the sender's IP of the data packet.
	SrcAgentID string
	// SrcPort is the sender's port of the data packet.
	SrcPort uint16
	// SrcID is the source domain ID.
	SrcID uint32
	// SetID is the flow set's template ID.
	SetID uint16
	// Data is the bytes slice of the data set. The header is not included.
	Data []byte
}

// Error implements error.
func (e *UnknownTemplateError) Error() string {
	return fmt.Sprintf("%s:%d unknown %s template id# %d for source ID %d",
		e.SrcAgentID, e.SrcPort, e.Protocol, e.SetID, e.SrcID)
}

// InvalidTemplateError indicates the template received is invalid
type InvalidTemplateError struct {
	// Protocol is the protocol name.
	Protocol string
	// SrcAgentID is the sender's IP of the data packet.
	SrcAgentID string
	// SrcID is the source domain ID.
	SrcID uint32
	// SetID is the flow set's template ID.
	SetID uint16
}

// Error implements error.
func (e *InvalidTemplateError) Error() string {
	return fmt.Sprintf("%s invalid %s template id# %d for source ID %d",
		e.SrcAgentID, e.Protocol, e.SetID, e.SrcID)
}
