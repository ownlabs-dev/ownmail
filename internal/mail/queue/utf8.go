package queue

import (
	"bufio"
	"bytes"
	"net/mail"
	"net/textproto"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Internationalized addresses (SMTPUTF8, RFC 6531).
//
// An envelope with non-ASCII characters can only go to a server that
// offers SMTPUTF8; MAIL then carries the parameter. When the receiving
// server does not offer it, the recipients that need it fail for good with
// 5.6.7 (RFC 6531 3.2): with an internationalized sender all of them, else
// only the internationalized recipients, while the others are delivered
// without it. A message whose header has internationalized addresses
// (RFC 6532) but whose envelope is ASCII declares SMTPUTF8 where it is
// offered and goes out as before where it is not: refusing it would bounce
// mail that most servers take.

// errNoUTF8 is the result for a recipient the receiving server cannot take
// because it does not offer SMTPUTF8.
var errNoUTF8 = result{outcome: permanent, status: "5.6.7",
	diag: "the receiving server does not accept addresses with non-ASCII characters"}

// headerAddressFields are the fields whose addresses decide whether a
// message's header is internationalized.
var headerAddressFields = []string{"From", "Sender", "Reply-To", "To", "Cc"}

// intlHeader tells whether the header (raw bytes, up to the empty line)
// has an address with non-ASCII characters in one of headerAddressFields.
func intlHeader(header []byte) bool {
	if config.IsASCII(string(header)) {
		return false
	}
	h, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(append(header, '\r', '\n')))).ReadMIMEHeader()
	if err != nil && len(h) == 0 {
		return false
	}
	for _, f := range headerAddressFields {
		for _, v := range h.Values(f) {
			list, err := (&mail.AddressParser{}).ParseList(v)
			if err != nil {
				continue
			}
			for _, a := range list {
				if !config.IsASCII(a.Address) {
					return true
				}
			}
		}
	}
	return false
}

// intlHeaderOf reads the header of m and tells whether it is
// internationalized (intlHeader); a message that cannot be read is not.
func (q *Queue) intlHeaderOf(m storage.QueuedMessage) bool {
	f, err := q.opts.Store.OpenQueued(m)
	if err != nil {
		return false
	}
	defer f.Close()
	return intlHeader(readHeader(f))
}
