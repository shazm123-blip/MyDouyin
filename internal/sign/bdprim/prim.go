package bdprim

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

func Rol32(value, count uint32) uint32 {
	n := count & 31
	if n == 0 {
		return value
	}
	return (value << n) | (value >> (32 - n))
}

func Ror32(value, count uint32) uint32 {
	n := count & 31
	if n == 0 {
		return value
	}
	return (value >> n) | (value << (32 - n))
}

func Ror64(value, count uint64) uint64 {
	n := count & 63
	if n == 0 {
		return value
	}
	return (value >> n) | (value << (64 - n))
}

func ReverseBits(value byte) byte {
	var result byte
	for i := 0; i < 8; i++ {
		result = (result << 1) | ((value >> i) & 1)
	}
	return result
}

func Zigzag(value int64) uint64 {
	return uint64((value << 1) ^ (value >> 63))
}

func LE32(value uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], value)
	return b[:]
}

func BE32(value uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], value)
	return b[:]
}

func MD5Raw(value []byte) [16]byte {
	return md5.Sum(value)
}

func GetIV(iv uint32, data []byte) uint32 {
	value := iv
	for i, b := range data {
		if i&1 == 0 {
			value = (value >> 4) ^ value ^ (value << 6) ^ uint32(b)
			continue
		}
		inner := (value >> 7) ^ value ^ (uint32(b) | (value << 12))
		value = ^inner
	}
	return value
}

func SumMD5(data []byte) uint32 {
	check := uint32(0x20220420)
	for i := 0; i < 12; i++ {
		var temp uint32
		if i&1 == 0 {
			temp = (check >> 3) ^ check
			check = uint32(data[i]) ^ (check << 7)
		} else {
			temp = (check >> 5) ^ check
			check = ^(uint32(data[i]) | (check << 11))
		}
		check ^= temp
	}
	return (check | 4) ^ 0x01000000
}

func Concat(parts ...[]byte) []byte {
	var n int
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func XORBytes(a, b []byte) []byte {
	out := append([]byte{}, a...)
	for i := range out {
		out[i] ^= b[i%len(b)]
	}
	return out
}

func MustB64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func MustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

const unreserved = "-_.!~*'()"

// EncodeComponent percent-encodes using the mobile signer's rules: ASCII
// alphanumerics plus "-_.!~*'()" remain literal; all other bytes use %XX.
func EncodeComponent(value string) string {
	var out strings.Builder
	for _, c := range []byte(value) {
		alpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if alpha || strings.IndexByte(unreserved, c) >= 0 {
			out.WriteByte(c)
		} else {
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}
	return out.String()
}

// EncodeQuery encodes ordered key/value pairs using EncodeComponent.
func EncodeQuery(pairs [][2]string) string {
	parts := make([]string, len(pairs))
	for i, kv := range pairs {
		parts[i] = EncodeComponent(kv[0]) + "=" + EncodeComponent(kv[1])
	}
	return strings.Join(parts, "&")
}

const sboxB64 = "+n0Ia5xZs0sEXznQOEqRmQBnpiCf9U2Ccybu3xhmgzOAAxn72f6uqqmwUsYL83klTni0NqxdGieeiNu9PGPsSRXBMB/cuFbUbM3KCUPINaPvHvSW0vwOcnuUhNHqRVpiAj/TEoE0K91+5ijypUYTATsh9mE3KSoN7Yyvv51cuyR2D3XkU4nhmI2xmmVwT1RMWKtub4sjxAcRDLrPoKSO2AU9FLLadMPX577Wf95IFj6FkKFVt3dCIsmGUC4X+WQxLJvxbRxEaOPpqJOXyzJX6+Vxaq3AzMfF/WAdoi1Hp+JRaV56zgpBtpWP97mH4DoGEIq1+FvV8LyS/3wvwugbQOwb2r26mJEMsiuDQTRn+wrYdrVGBVlhI3WQhyrjUBVMrLF5667llUcEaPCGPVGLD8qO5LlO8hKCvA7V9+8oJc9bXelqVQLhM76T5/WtnT45JKji+hdX0HoNCDDWuKON/QeaxB5uImSX0h2wv0VmP2zd2yeApxHcpsVS+MC2yFwAc2B7oBkTqsk1SEvTpM2fmfMQREBUfin0Bh+iq6EvPPavhWI2IX9e3yAas7Tm/3KEj2UmlFp36kN4x0rMLBRrxuh0U/zUHM4xcAMYjJY4MonxOl/X+alpt2M3WMI7w3HLnpIBigtNiJu7T21v4P6lSd5WFgntnMEt7oF92XzRLkJbTcGmXepE/UVOG6E/0YnhfS+q26utWcuxzpooyeD2cDlK1/8w9d28VzsRjbLuALbmGlp8+d7EzS6Au7lMpZ+ECMZvQmzwJ+eLOpxR+2chdUExp8ogQyq3v9l68rX4jCwjg0+PYKAEEzcU4wHFY2ZcdIHfWL1okD3SszT0GZMyKdZJrg1L2AeerB4tC0C4crp2EHGo5FYdSP7lwkeR2ocmnR+Ia8CYviUJlzOjhRZef9xuVOn3qcjow3fQgivsAmKKkg4+sA8F8/GWeDiGNhg8JM8KtFPMYWWkx5TVFX5t73kiNRJqjlIGVXtGZFCV4gzt0xcDopuZ6xz8r9Rzafpf9ywev8jh8592gHFIqpStZPuJxmDDMrNN0uBE3V+oscdoIzTJbRJ/t+sVvqnReJOgDJKk10fjisJwqyZBmnmn2BSFj8BvVtCMEbkuPOKdzw7eA11GPs04Qw8zWtkaZWwiO/wwpojqN6K0jY5RnNZA7vn4hPSul+nKCkVnVwQvg1zVxcSCtqORmB9KrJaBbssbCQivGJVJfVTt+hYxOtq4ZvWl8f4QAQZ0zGPffCgl9s6yT4vlvIdpu4YhBwA25wtQWZsc6GJYGWHyvSdeuh3mmUI9DSq13Fsp8C1MU3tqc04/df9LoTUXVXI5INOw/e8C7Hd+5CvbkMEFnnrUUmskEw=="

func SBox() []byte {
	return MustB64(sboxB64)
}

func MedusaSignKey() []byte {
	return MustHex("8ebdfa3806ecc5cee79423e6029ed82540bc2218bb7eaef71cb691f7aa8aa2f5")
}

func MedusaAESKey() []byte {
	return MustHex("f1593376766ea98d34f31b057a9d5be4")
}

func MedusaAESIV() []byte {
	return MustHex("1fe109a4125283f418de9e051a969e12")
}
