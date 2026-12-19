package main

import (
	"bytes"
	"encoding/binary"
	"slices"
	"time"

	"golang.org/x/crypto/ssh"
)

// buildKRL encodes an OpenSSH Key Revocation List that revokes the given
// certificate serials signed by ca. sshd reads it through RevokedKeys.
//
// Format: https://github.com/openssh/openssh-portable/blob/master/PROTOCOL.krl
func buildKRL(ca ssh.PublicKey, serials []uint64, version uint64, now time.Time) []byte {
	const (
		sectionCertificates = 0x01
		certSerialList      = 0x20
	)

	var b bytes.Buffer
	b.WriteString("SSHKRL\n\x00")  // KRL_MAGIC
	putU32(&b, 1)                  // KRL_FORMAT_VERSION
	putU64(&b, version)            // krl_version
	putU64(&b, uint64(now.Unix())) // generated_date
	putU64(&b, 0)                  // flags
	putString(&b, nil)             // reserved
	putString(&b, []byte("ssh-magics lab KRL"))

	if len(serials) > 0 {
		sorted := slices.Clone(serials)
		slices.Sort(sorted)

		var list bytes.Buffer
		for _, s := range sorted {
			putU64(&list, s)
		}

		var sect bytes.Buffer
		putString(&sect, ca.Marshal()) // which CA these serials belong to
		putString(&sect, nil)          // reserved
		sect.WriteByte(certSerialList)
		putString(&sect, list.Bytes())

		b.WriteByte(sectionCertificates)
		putString(&b, sect.Bytes())
	}
	return b.Bytes()
}

func putU32(b *bytes.Buffer, v uint32) { b.Write(binary.BigEndian.AppendUint32(nil, v)) }
func putU64(b *bytes.Buffer, v uint64) { b.Write(binary.BigEndian.AppendUint64(nil, v)) }
func putString(b *bytes.Buffer, s []byte) {
	putU32(b, uint32(len(s)))
	b.Write(s)
}
