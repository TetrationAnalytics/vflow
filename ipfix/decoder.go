//: ----------------------------------------------------------------------------
//: Copyright (C) 2017 Verizon.  All Rights Reserved.
//: All Rights Reserved
//:
//: file:    decoder.go
//: details: decodes IPFIX packets
//: author:  Mehrdad Arshad Rad
//: date:    02/01/2017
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

package ipfix

import (
	"fmt"
	"io"
	"net"

	"github.com/hashicorp/go-multierror"

	verr "github.com/EdgeCast/vflow/error"
	"github.com/EdgeCast/vflow/log"
	"github.com/EdgeCast/vflow/reader"
)

const (
	expectedVersion = 0x000a
	protocolStr     = "ipfix"
)

// Decoder represents IPFIX payload and remote address
type Decoder struct {
	raddr  net.IP
	rport  uint16
	reader *reader.Reader
}

// MessageHeader represents IPFIX message header
type MessageHeader struct {
	Version    uint16 // Version of IPFIX to which this Message conforms
	Length     uint16 // Total length of the IPFIX Message, measured in octets
	ExportTime uint32 // Time at which the IPFIX Message Header leaves the Exporter
	SequenceNo uint32 // Incremental sequence counter modulo 2^32
	DomainID   uint32 // A 32-bit id that is locally unique to the Exporting Process
}

// TemplateHeader represents template fields
type TemplateHeader struct {
	TemplateID      uint16
	FieldCount      uint16
	ScopeFieldCount uint16
}

// TemplateRecord represents template records
type TemplateRecord struct {
	TemplateID           uint16                   `json:"template_id,omitempty"`
	FieldCount           uint16                   `json:"field_count,omitempty"`
	FieldSpecifiers      []TemplateFieldSpecifier `json:"field_specifiers,omitempty"`
	ScopeFieldCount      uint16                   `json:"scope_field_count,omitempty"`
	ScopeFieldSpecifiers []TemplateFieldSpecifier `json:"scope_field_specifiers,omitempty"`
	Length               uint16                   `json:"length,omitempty"`
}

// TemplateFieldSpecifier represents field properties
type TemplateFieldSpecifier struct {
	ElementID    uint16 `json:"element_id,omitempty"`
	Length       uint16 `json:"length,omitempty"`
	EnterpriseNo uint32 `json:"enterprise_no,omitempty"`
}

// Message represents IPFIX decoded data
type Message struct {
	AgentID   string
	Header    MessageHeader
	Templates []TemplateRecord
	DataSets  [][]DecodedField
}

// DecodedField represents a decoded field
type DecodedField struct {
	ID           uint16
	Value        interface{}
	EnterpriseNo uint32
	Name         string
	TemplateID   uint16
	Source       net.IP
}

// SetHeader represents set header fields
type SetHeader struct {
	SetID  uint16
	Length uint16
}

type nonfatalError struct {
	error
}

var rpcChan = make(chan RPCRequest, 1)

// NewDecoder constructs a decoder
func NewDecoder(raddr net.IP, rport uint16, b []byte) *Decoder {
	return &Decoder{raddr: raddr, rport: rport, reader: reader.NewReader(b)}
}

// Decode decodes the IPFIX raw data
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

// RFC 7011 - part 3.B IPFIX Message Format
// +----------------------------------------------------+
// | Message Header                                     |
// +----------------------------------------------------+
// | Set                                                |
// +----------------------------------------------------+
// | Set                                                |
// +----------------------------------------------------+
//   ...
// +----------------------------------------------------+
// | Set                                                |
// +----------------------------------------------------+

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

	setID := setHeader.SetID
	srcID := msg.Header.DomainID
	srcAgentID := msg.AgentID

	var tr TemplateRecord
	var err error
	// This check is somewhat redundant with the switch-clause below, but the retrieve() operation should not be executed inside the loop.
	if setID > 255 {
		var ok bool
		if tr, ok = mem.Retrieve(setID, d.raddr, d.rport, srcID); !ok {
			select {
			case rpcChan <- RPCRequest{
				ID: setHeader.SetID,
				IP: d.raddr,
			}:
			default:
			}
			unknownTemplateErr := &verr.UnknownTemplateError{
				Protocol:   protocolStr,
				SrcAgentID: srcAgentID,
				SrcPort:    d.rport,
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
		if setID == 2 || setID == 3 {
			// Template record or template option record

			// Check if only padding is left in this set. A template id of zero indicates padding bytes, which MUST be zero.
			if templateID, err := d.reader.PeekUint16(); err == nil && templateID == 0 {
				break
			}

			tr := TemplateRecord{}
			if setID == 2 {
				err = tr.unmarshal(d.reader)
			} else {
				err = tr.unmarshalOpts(d.reader)
			}
			if err == nil {
				mem.Insert(tr.TemplateID, d.raddr, d.rport, tr, msg.Header.DomainID)
				msg.Templates = append(msg.Templates, tr)
			}
		} else if setID >= 4 && setID <= 255 {
			// Reserved set, do not read any records
			break
		} else if setID == 0 {
			// Invalid set
			return verr.ErrInvalidSetID
		} else {
			if r := remainingBytes(); r < int(tr.Length) {
				// In this case, the template/data were probably incorrect/corrupted,
				// the decode data would not be reliable. Return the error and stop
				// processing current packet. No need to skip left over bytes,
				// since current packet should be discarded directly.
				return fmt.Errorf("not enough bytes to decode ipfix template for "+
					"SetID %d SrcAgentID %s SrcID %d (template Record: %d, Length: %d): "+
					"setHeader.Length: %d remaining bytes %d",
					setID, srcAgentID, srcID, tr.TemplateID, tr.Length,
					setHeader.Length, r)
			}
			if !tr.validate() {
				return fmt.Errorf("invalid ipfix template for "+
					"SetID %d SrcAgentID %s SrcID %d (template Record: %d)",
					setID, srcAgentID, srcID, tr.TemplateID)
			}
			// Data set
			var data []DecodedField
			if data, err = d.decodeData(tr); err == nil {
				msg.DataSets = append(msg.DataSets, data)
			}
		}
	}

	// Skip the rest of the set in order to properly continue with the next set
	// This is necessary if the set is padded, has a reserved set ID, or a nonfatal error occurred
	leftoverBytes := remainingBytes()
	if leftoverBytes > 0 {
		if _, skipErr := d.reader.Read(leftoverBytes); skipErr != nil {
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

// RFC 7011 - part 3.1. Message Header Format
// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |       Version Number          |            Length             |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |                           Export Time                         |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |                       Sequence Number                         |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |                    Observation Domain ID                      |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (h *MessageHeader) unmarshal(r *reader.Reader) error {
	var err error

	if h.Version, err = r.Uint16(); err != nil {
		return err
	}

	if h.Length, err = r.Uint16(); err != nil {
		return err
	}

	if h.ExportTime, err = r.Uint32(); err != nil {
		return err
	}

	if h.SequenceNo, err = r.Uint32(); err != nil {
		return err
	}

	if h.DomainID, err = r.Uint32(); err != nil {
		return err
	}

	return nil
}

func (h *MessageHeader) validate() error {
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

// RFC 7011 - part 3.3.2 Set Header Format
// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |          Set ID               |          Length               |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (h *SetHeader) unmarshal(r *reader.Reader) error {
	var err error

	if h.SetID, err = r.Uint16(); err != nil {
		return err
	}

	if h.Length, err = r.Uint16(); err != nil {
		return err
	}

	return nil
}

// RFC 7011
// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |       Set ID = (2 or 3)       |          Length               |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |         Template ID           |         Field Count           |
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

// RFC 7011 3.4.2.2.  Options Template Record Format
// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |          Set ID = 3           |          Length               |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |         Template ID           |         Field Count = N + M   |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |     Scope Field Count = N     |0|  Scope 1 Infor. Element id. |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (t *TemplateHeader) unmarshalOpts(r *reader.Reader) error {
	var err error

	if t.TemplateID, err = r.Uint16(); err != nil {
		return err
	}

	if t.FieldCount, err = r.Uint16(); err != nil {
		return err
	}

	if t.ScopeFieldCount, err = r.Uint16(); err != nil {
		return err
	}

	return nil
}

// RFC 7011
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |E|  Information Element ident. |        Field Length           |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |                      Enterprise Number                        |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (f *TemplateFieldSpecifier) unmarshal(r *reader.Reader) error {
	var err error

	if f.ElementID, err = r.Uint16(); err != nil {
		return err
	}

	if f.Length, err = r.Uint16(); err != nil {
		return err
	}

	if f.ElementID > 0x8000 {
		f.ElementID = f.ElementID & 0x7fff
		if f.EnterpriseNo, err = r.Uint32(); err != nil {
			return err
		}
	} else {
		f.EnterpriseNo = 0
	}

	return nil
}

//  0                   1                   2                   3
//  0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |          Set ID = 2           |          Length               |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |      Template ID = 256        |         Field Count = N       |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |1| Information Element id. 1.1 |        Field Length 1.1       |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |                    Enterprise Number  1.1                     |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |0| Information Element id. 1.2 |        Field Length 1.2       |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// |             ...               |              ...              |
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (tr *TemplateRecord) unmarshal(r *reader.Reader) error {
	var (
		th = TemplateHeader{}
		tf = TemplateFieldSpecifier{}
	)

	if err := th.unmarshal(r); err != nil {
		return err
	}
	tr.TemplateID = th.TemplateID
	tr.FieldCount = th.FieldCount

	for i := th.FieldCount; i > 0; i-- {
		if err := tf.unmarshal(r); err != nil {
			return err
		}
		tr.FieldSpecifiers = append(tr.FieldSpecifiers, tf)
		tr.Length += tf.Length
	}
	return nil
}

//  0                   1                   2                   3
//  0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |          Set ID = 3           |          Length               |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |         Template ID = X       |         Field Count = N + M   |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |     Scope Field Count = N     |0|  Scope 1 Infor. Element id. |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |     Scope 1 Field Length      |0|  Scope 2 Infor. Element id. |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |     Scope 2 Field Length      |             ...               |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |            ...                |1|  Scope N Infor. Element id. |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |     Scope N Field Length      |   Scope N Enterprise Number  ...
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// ...  Scope N Enterprise Number   |1| Option 1 Infor. Element id. |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |    Option 1 Field Length      |  Option 1 Enterprise Number  ...
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
// ... Option 1 Enterprise Number   |              ...              |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |             ...               |0| Option M Infor. Element id. |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//  |     Option M Field Length     |      Padding (optional)       |
//  +-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+

func (tr *TemplateRecord) unmarshalOpts(r *reader.Reader) error {
	var (
		th = TemplateHeader{}
		tf = TemplateFieldSpecifier{}
	)

	if err := th.unmarshalOpts(r); err != nil {
		return err
	}
	tr.TemplateID = th.TemplateID
	tr.FieldCount = th.FieldCount
	tr.ScopeFieldCount = th.ScopeFieldCount

	for i := th.ScopeFieldCount; i > 0; i-- {
		if err := tf.unmarshal(r); err != nil {
			return err
		}
		tr.ScopeFieldSpecifiers = append(tr.ScopeFieldSpecifiers, tf)
		tr.Length += tf.Length
	}

	for i := th.FieldCount - th.ScopeFieldCount; i > 0; i-- {
		if err := tf.unmarshal(r); err != nil {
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

func (d *Decoder) getDataLength(fieldSpecifierLen uint16, t FieldType) (uint16, error) {
	var (
		err        error
		readLength uint16
	)

	r := d.reader

	if (t == String || t == OctetArray || t == Unknown) && (fieldSpecifierLen == 65535) {
		var len8 uint8
		if len8, err = r.Uint8(); err != nil {
			return 0, err
		} else if len8 == 255 {
			if readLength, err = r.Uint16(); err != nil {
				return 0, err
			}
		} else {
			readLength = uint16(len8)
		}
	} else {
		readLength = fieldSpecifierLen
	}

	return readLength, nil
}

func (d *Decoder) decodeData(tr TemplateRecord) ([]DecodedField, error) {
	var (
		fields     []DecodedField
		err        error
		b          []byte
		readLength uint16
		fieldType  FieldType
	)

	r := d.reader

	for i := 0; i < len(tr.ScopeFieldSpecifiers); i++ {
		m, ok := InfoModel[ElementKey{
			tr.ScopeFieldSpecifiers[i].EnterpriseNo,
			tr.ScopeFieldSpecifiers[i].ElementID,
		}]

		if ok {
			fieldType = m.Type
		} else {
			fieldType = Unknown
		}

		if readLength, err = d.getDataLength(tr.ScopeFieldSpecifiers[i].Length, fieldType); err != nil {
			return nil, err
		}

		if b, err = r.Read(int(readLength)); err != nil {
			return nil, err
		}

		if !ok {
			continue
		}

		fields = append(fields, DecodedField{
			ID:           m.FieldID,
			Value:        Interpret(&b, m.Type),
			EnterpriseNo: tr.ScopeFieldSpecifiers[i].EnterpriseNo,
			Name:         m.Name,
			TemplateID:   tr.TemplateID,
			Source:       d.raddr,
		})
	}

	for i := 0; i < len(tr.FieldSpecifiers); i++ {
		m, ok := InfoModel[ElementKey{
			tr.FieldSpecifiers[i].EnterpriseNo,
			tr.FieldSpecifiers[i].ElementID,
		}]

		if ok {
			fieldType = m.Type
		} else {
			fieldType = Unknown
		}

		if readLength, err = d.getDataLength(tr.FieldSpecifiers[i].Length, fieldType); err != nil {
			return nil, err
		}

		if b, err = r.Read(int(readLength)); err != nil {
			return nil, err
		}

		if !ok {
			continue
		}

		fields = append(fields, DecodedField{
			ID:           m.FieldID,
			Value:        Interpret(&b, m.Type),
			EnterpriseNo: tr.FieldSpecifiers[i].EnterpriseNo,
			Name:         m.Name,
			TemplateID:   tr.TemplateID,
			Source:       d.raddr,
		})
	}

	if len(fields) == 0 {
		return nil, verr.ErrNoFieldsDecoded
	}

	return fields, nil
}

// RetryUnknownTemplateError retry the decode of an unknown template error.
func RetryUnknownTemplateError(mem MemCache, uErr *verr.UnknownTemplateError) (*Message, error) {
	addr := net.ParseIP(uErr.SrcAgentID)
	tr, ok := mem.Retrieve(uErr.SetID, addr, uErr.SrcPort, uErr.SrcID)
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
