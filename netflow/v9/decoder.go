//: ----------------------------------------------------------------------------
//: Copyright (C) 2017 Verizon.  All Rights Reserved.
//: All Rights Reserved
//:
//: file:    decoder.go
//: details: decodes netflow version 9 packets
//: author:  Mehrdad Arshad Rad
//: date:    04/10/2017
//:
//: Licensed under the Apache License, Version 2.0 (the "License");
//: you may not use this file except in compliance with the License.
//: You may obtain a copy of the License at
//:
//:     http://www.apache.org/licenses/LICENSE-2.0
//:
//: Unless required by applicable law or agreed to in writing, software
//: distributed under the License is distributed on an "AS IS" BASIS,
//: WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//: See the License for the specific language governing permissions and
//: limitations under the License.
//: ----------------------------------------------------------------------------

package netflow9

import (
	"fmt"
	"io"
	"net"

	"github.com/hashicorp/go-multierror"

	verr "github.com/EdgeCast/vflow/error"
	"github.com/EdgeCast/vflow/ipfix"
	"github.com/EdgeCast/vflow/log"
	"github.com/EdgeCast/vflow/reader"
)

const (
	expectedVersion = 9
	protocolStr     = "netflowv9"
)

// PacketHeader represents Netflow v9  packet header
type PacketHeader struct {
	Version   uint16 // Version of Flow Record format exported in this packet
	Count     uint16 // The total number of records in the Export Packet
	SysUpTime uint32 // Time in milliseconds since this device was first booted
	UNIXSecs  uint32 // Time in seconds since 0000 UTC 197
	SeqNum    uint32 // Incremental sequence counter of all Export Packets
	SrcID     uint32 // A 32-bit value that identifies the Exporter
}

// SetHeader represents netflow v9 data flowset id and length
type SetHeader struct {
	FlowSetID uint16 // FlowSet ID value 0:: template, 1:: options template, 255< :: data
	Length    uint16 // Total length of this FlowSet
}

// TemplateHeader represents netflow v9 data template id and field count
type TemplateHeader struct {
	TemplateID     uint16 // Template ID
	FieldCount     uint16 // Number of fields in this Template Record
	OptionLen      uint16 // The length in bytes of any Scope field definition (Option)
	OptionScopeLen uint16 // The length in bytes of any options field definitions (Option)
}

// TemplateFieldSpecifier represents field properties
type TemplateFieldSpecifier struct {
	ElementID uint16 `json:"element_id,omitempty"`
	Length    uint16 `json:"length,omitempty"`
}

// TemplateRecord represents template fields
type TemplateRecord struct {
	TemplateID           uint16                   `json:"template_id,omitempty"`
	FieldCount           uint16                   `json:"field_count,omitempty"`
	FieldSpecifiers      []TemplateFieldSpecifier `json:"field_specifiers,omitempty"`
	ScopeFieldCount      uint16                   `json:"scope_field_count,omitempty"`
	ScopeFieldSpecifiers []TemplateFieldSpecifier `json:"scope_field_specifiers,omitempty"`
	Length               uint16                   `json:"length,omitempty"`
}

// DecodedField represents a decoded field
type DecodedField struct {
	ID     uint16
	Value  interface{}
	Name   string
	Source net.IP
}

// Decoder represents Netflow payload and remote address
type Decoder struct {
	raddr  net.IP
	reader *reader.Reader
}

// Message represents Netflow decoded data
type Message struct {
	AgentID   string
	Header    PacketHeader
	Templates []TemplateRecord
	DataSets  [][]DecodedField
}

//   The Packet Header format is specified as:
//
//    0                   1                   2                   3
//    0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
//   +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//   |       Version Number          |            Count              |
//   +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//   |                           sysUpTime                           |
//   +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//   |                           UNIX Secs                           |
//   +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//   |                       Sequence Number                         |
//   +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//   |                        Source ID                              |
//   +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (h *PacketHeader) unmarshal(r *reader.Reader) error {
	var err error

	if h.Version, err = r.Uint16(); err != nil {
		return err
	}

	if h.Count, err = r.Uint16(); err != nil {
		return err
	}

	if h.SysUpTime, err = r.Uint32(); err != nil {
		return err
	}

	if h.UNIXSecs, err = r.Uint32(); err != nil {
		return err
	}

	if h.SeqNum, err = r.Uint32(); err != nil {
		return err
	}

	if h.SrcID, err = r.Uint32(); err != nil {
		return err
	}

	return nil
}

func (h *PacketHeader) validate() error {
	if h.Version != expectedVersion {
		return &verr.InvalidProtocolVersionError{
			Expected: expectedVersion,
			Received: h.Version,
			Protocol: protocolStr,
		}
	}

	// TODO: needs more validation

	return nil
}

// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |        FlowSet ID             |          Length               |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (h *SetHeader) unmarshal(r *reader.Reader) error {
	var err error

	if h.FlowSetID, err = r.Uint16(); err != nil {
		return err
	}

	if h.Length, err = r.Uint16(); err != nil {
		return err
	}

	return nil
}

// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |        Template ID            |         Field Count           |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (t *TemplateHeader) unmarshal(r *reader.Reader) error {
	var err error

	if t.TemplateID, err = r.Uint16(); err != nil {
		return err
	}

	if t.FieldCount, err = r.Uint16(); err != nil {
		return err
	}

	return nil
}

func (t *TemplateHeader) unmarshalOpts(r *reader.Reader) error {
	var err error

	if t.TemplateID, err = r.Uint16(); err != nil {
		return err
	}

	if t.OptionScopeLen, err = r.Uint16(); err != nil {
		return err
	}

	if t.OptionLen, err = r.Uint16(); err != nil {
		return err
	}

	return nil
}

// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |        Field Type             |         Field Length          |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (f *TemplateFieldSpecifier) unmarshal(r *reader.Reader) error {
	var err error

	if f.ElementID, err = r.Uint16(); err != nil {
		return err
	}

	if f.Length, err = r.Uint16(); err != nil {
		return err
	}

	return nil
}

// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |      Template ID 256          |         Field Count           |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |        Field Type 1           |         Field Length 1        |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |        Field Type 2           |         Field Length 2        |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |             ...               |              ...              |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |        Field Type N           |         Field Length N        |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (tr *TemplateRecord) unmarshal(r *reader.Reader) error {
	var (
		th  = TemplateHeader{}
		tf  = TemplateFieldSpecifier{}
		err error
	)

	if err = th.unmarshal(r); err != nil {
		return err
	}

	tr.TemplateID = th.TemplateID
	tr.FieldCount = th.FieldCount

	for i := th.FieldCount; i > 0; i-- {
		if err = tf.unmarshal(r); err != nil {
			return err
		}
		tr.FieldSpecifiers = append(tr.FieldSpecifiers, tf)
		tr.Length += tf.Length
	}

	return nil
}

// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |       FlowSet ID = 1          |          Length               |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |         Template ID           |      Option Scope Length      |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |        Option Length          |       Scope 1 Field Type      |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |     Scope 1 Field Length      |               ...             |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |     Scope N Field Length      |      Option 1 Field Type      |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |     Option 1 Field Length     |             ...               |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |     Option M Field Length     |           Padding             |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (tr *TemplateRecord) unmarshalOpts(r *reader.Reader) error {
	var (
		th  = TemplateHeader{}
		tf  = TemplateFieldSpecifier{}
		err error
	)

	if err = th.unmarshalOpts(r); err != nil {
		return err
	}

	tr.TemplateID = th.TemplateID

	for i := th.OptionScopeLen / 4; i > 0; i-- {
		if err = tf.unmarshal(r); err != nil {
			return err
		}

		tr.ScopeFieldSpecifiers = append(tr.ScopeFieldSpecifiers, tf)
		tr.Length += tf.Length
	}

	for i := th.OptionLen / 4; i > 0; i-- {
		if err = tf.unmarshal(r); err != nil {
			return err
		}

		tr.FieldSpecifiers = append(tr.FieldSpecifiers, tf)
		tr.Length += tf.Length
	}

	return nil
}

func (tr *TemplateRecord) validate() bool {
	if len(tr.FieldSpecifiers) == 0 && len(tr.ScopeFieldSpecifiers) == 0 {
		return false
	}
	return true
}

func (d *Decoder) decodeData(tr TemplateRecord) ([]DecodedField, error) {
	var (
		fields []DecodedField
		err    error
		b      []byte
	)

	r := d.reader

	for i := 0; i < len(tr.ScopeFieldSpecifiers); i++ {
		b, err = r.Read(int(tr.ScopeFieldSpecifiers[i].Length))
		if err != nil {
			return nil, err
		}

		m, ok := ipfix.InfoModel[ipfix.ElementKey{
			0,
			tr.ScopeFieldSpecifiers[i].ElementID,
		}]

		if !ok {
			continue
		}

		fields = append(fields, DecodedField{
			ID:     m.FieldID,
			Value:  ipfix.Interpret(&b, m.Type),
			Name:   m.Name,
			Source: d.raddr,
		})
	}

	for i := 0; i < len(tr.FieldSpecifiers); i++ {
		b, err = r.Read(int(tr.FieldSpecifiers[i].Length))
		if err != nil {
			return nil, err
		}

		m, ok := ipfix.InfoModel[ipfix.ElementKey{
			0,
			tr.FieldSpecifiers[i].ElementID,
		}]

		if !ok {
			continue
		}

		fields = append(fields, DecodedField{
			ID:     m.FieldID,
			Value:  ipfix.Interpret(&b, m.Type),
			Name:   m.Name,
			Source: d.raddr,
		})
	}

	return fields, nil
}

// NewDecoder constructs a decoder
func NewDecoder(raddr net.IP, b []byte) *Decoder {
	return &Decoder{raddr, reader.NewReader(b)}
}

// Decode decodes the flow records
func (d *Decoder) Decode(mem MemCache) (*Message, error) {
	msg := new(Message)

	// IPFIX Message Header decoding
	if err := msg.Header.unmarshal(d.reader); err != nil {
		return nil, err
	}
	// IPFIX Message Header validation
	if err := msg.Header.validate(); err != nil {
		return nil, err
	}

	// Add source IP address as Agent ID
	msg.AgentID = d.raddr.String()

	// In case there are multiple non-fatal errors, collect them and report all of them.
	// The rest of the received sets will still be interpreted, until a fatal error is encountered.
	// A non-fatal error is for example an illegal data record or unknown template id.
	var decodeErrors *multierror.Error
	for d.reader.Len() > 4 {
		if err := d.decodeSet(mem, msg); err != nil {
			switch err.(type) {
			case *verr.UnknownTemplateError, *verr.InvalidTemplateError:
				decodeErrors = multierror.Append(decodeErrors, err)
			default:
				return msg, err
			}
		}
	}

	return msg, decodeErrors.ErrorOrNil()
}

func (d *Decoder) decodeSet(mem MemCache, msg *Message) error {
	startCount := d.reader.ReadCount()

	setHeader := new(SetHeader)
	if err := setHeader.unmarshal(d.reader); err != nil {
		return err
	}
	if setHeader.Length < 4 {
		return io.ErrUnexpectedEOF
	}
	remainingBytes := func() int {
		return int(setHeader.Length) - (d.reader.ReadCount() - startCount)
	}

	setID := setHeader.FlowSetID
	srcID := msg.Header.SrcID
	srcAgentID := msg.AgentID

	var tr TemplateRecord
	var err error
	// This check is somewhat redundant with the switch-clause below, but the retrieve() operation should not be executed inside the loop.
	if setID > 255 {
		var ok bool
		tr, ok = mem.Retrieve(setID, d.raddr, srcID)
		if !ok {
			unknownTemplateErr := &verr.UnknownTemplateError{
				Protocol:   protocolStr,
				SrcAgentID: srcAgentID,
				SrcID:      srcID,
				SetID:      setID,
			}
			// Read the remaining bytes of the data set store it in the error if
			// available.
			data, pErr := d.reader.Peek(remainingBytes())
			if pErr == nil {
				unknownTemplateErr.Data = make([]byte, len(data))
				copy(unknownTemplateErr.Data, data)
			}
			err = unknownTemplateErr
		} else if !tr.validate() {
			err = &verr.InvalidTemplateError{
				Protocol:   protocolStr,
				SrcAgentID: srcAgentID,
				SrcID:      srcID,
				SetID:      setID,
			}
		} else {
			log.Logger.Printf("%s retrieved template id# %d from srcID %d",
				srcAgentID, setID, srcID,
			)
		}
	}

	// the next set should be greater than 4 bytes otherwise that's padding
	for err == nil && remainingBytes() > 4 && d.reader.Len() > 4 {
		if setID == 0 || setID == 1 {
			// Template record or template option record
			tr := TemplateRecord{}
			if setID == 0 {
				err = tr.unmarshal(d.reader)
			} else {
				err = tr.unmarshalOpts(d.reader)
			}
			if err == nil {
				mem.Insert(tr.TemplateID, d.raddr, tr, srcID)
				msg.Templates = append(msg.Templates, tr)
			}
		} else if setID >= 2 && setID <= 255 {
			// Reserved set, do not read any records
			break
		} else {
			if r := remainingBytes(); r < int(tr.Length) {
				// In this case, the template/data were probably incorrect/corrupted,
				// the decode data would not be reliable. Return the error and stop
				// processing current packet. No need to skip left over bytes,
				// since current packet should be discarded directly.
				return fmt.Errorf("not enough bytes to decode netflow template for "+
					"SetID %d SrcAgentID %s SrcID %d (template Record: %d, Length: %d): "+
					"setHeader.Length: %d remaining bytes %d",
					setID, srcAgentID, srcID, tr.TemplateID, tr.Length,
					setHeader.Length, r)
			}
			if !tr.validate() {
				return fmt.Errorf("invalid netflow template for "+
					"SetID %d SrcAgentID %s SrcID %d (template Record: %d)",
					setID, srcAgentID, srcID, tr.TemplateID)
			}
			// Data set
			var data []DecodedField
			data, err = d.decodeData(tr)
			if err == nil {
				msg.DataSets = append(msg.DataSets, data)
			}
		}
	}

	// Skip the rest of the set in order to properly continue with the next set
	// This is necessary if the set is padded, has a reserved set ID, or a nonfatal error occurred
	leftoverBytes := remainingBytes()
	if leftoverBytes > 0 {
		_, skipErr := d.reader.Read(int(leftoverBytes))
		if skipErr != nil {
			log.Logger.Printf("error while skipping leftover bytes for "+
				"SetID %d SrcAgentID %s SrcID %d (template Record: %d, Length: %d): "+
				"setHeader.Length: %d, leftover bytes: %d, startCount: %d, curPointer: %d",
				setID, srcAgentID, srcID, tr.TemplateID, tr.Length,
				setHeader.Length, leftoverBytes, startCount, d.reader.ReadCount())
			err = skipErr
		}
	} else if leftoverBytes < 0 {
		log.Logger.Printf("negative leftover bytes for "+
			"SetID %d SrcAgentID %s SrcID %d (template Record: %d, Length: %d): "+
			"setHeader.Length: %d, leftover: %d, startCount: %d, curPointer: %d",
			setID, srcAgentID, srcID, tr.TemplateID, tr.Length,
			setHeader.Length, leftoverBytes, startCount, d.reader.ReadCount())
	}

	return err
}

// RetryUnknownTemplateError retry the decode of an unknown template error.
func RetryUnknownTemplateError(mem MemCache, uErr *verr.UnknownTemplateError) (*Message, error) {
	addr := net.ParseIP(uErr.SrcAgentID)
	tr, ok := mem.Retrieve(uErr.SetID, addr, uErr.SrcID)
	if !ok {
		return nil, uErr
	}
	decoder := Decoder{
		raddr:  addr,
		reader: reader.NewReader(uErr.Data),
	}
	data, err := decoder.decodeData(tr)
	if err != nil {
		return nil, err
	}
	msg := &Message{
		AgentID:  uErr.SrcAgentID,
		DataSets: [][]DecodedField{data},
	}
	return msg, nil
}
