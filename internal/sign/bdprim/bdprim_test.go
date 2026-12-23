package bdprim

import (
	"bytes"
	"encoding/hex"
	"math"
	"testing"
)

func TestSM3StandardVector(t *testing.T) {
	sum := SM3Sum([]byte("abc"))
	const want = "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("SM3Sum(\"abc\") = %s, want %s", got, want)
	}
}

func TestKeyHashAndXmxorVectors(t *testing.T) {
	hash, seed := KeyHash(MedusaSignKey(), 2378451149)
	if got, want := hex.EncodeToString(hash[:]), "1b35023431b99a949ab7b70fc50a30216076492a6229d102a7a33fa3a1104170"; got != want {
		t.Fatalf("KeyHash hash = %s, want %s", got, want)
	}
	if got, want := hex.EncodeToString(seed[:]), "b0dff9ff"; got != want {
		t.Fatalf("KeyHash seed = %s, want %s", got, want)
	}
	if got, want := hex.EncodeToString(Xmxor([]byte("0123456789abcdefghij"), hash[:])), "5c69c37694106e8cbdb2e074619a1dda6c5a5a65"; got != want {
		t.Fatalf("Xmxor = %s, want %s", got, want)
	}
}

func TestGorgonAndHeliosVectors(t *testing.T) {
	const query = "iid=7100000000000012&device_id=7100000000000011&ac=wifi&channel=update_64&aid=8662&app_name=novelread&version_code=71332&version_name=7.1.3.32&device_platform=android&os=android&ssmix=a&device_type=25053RT47C&device_brand=Redmi&language=zh&os_api=36&os_version=16&manifest_version_code=71332&resolution=1280*2772&dpi=520&update_version_code=71332&host_abi=arm64-v8a&dragon_device_type=phone&pv_player=71332&compliance_status=0&need_personal_recommend=1&player_so_load=1&is_android_pad_screen=0&ts=1700000000&_rticket=1700000000123"
	if got, want := XGorgonFlags(query, []byte(`{"a":1}`), true, 1700000000, 0x1234, 67503104, []byte{0x40, 0x01}), "84043412400154ed198c3230d5ff1364e71df6105a46126993c0"; got != want {
		t.Fatalf("XGorgonFlags = %s, want %s", got, want)
	}
	if got, want := Helios(1700000000, 2028160147, "1588093228", "1967"), "k0TjeHB0e6z7jKrzVEdc7AgJOvAJLAmCsz9hNH7m/p6kqBmX"; got != want {
		t.Fatalf("Helios = %s, want %s", got, want)
	}
}

func TestEncodeQueryAndProtoHelpers(t *testing.T) {
	got := EncodeQuery([][2]string{{"mobile", "+86 13800138000"}, {"ok", "a-_.!~*'()"}})
	want := "mobile=%2B86%2013800138000&ok=a-_.!~*'()"
	if got != want {
		t.Fatalf("EncodeQuery = %q, want %q", got, want)
	}
	if ProtoBytes(1, nil) != nil {
		t.Fatal("ProtoBytes(empty) must return nil")
	}
	if got := hex.EncodeToString(ProtoSInt(2, -1)); got != "1001" {
		t.Fatalf("ProtoSInt(2, -1) = %s, want 1001", got)
	}
	if got := hex.EncodeToString(ProtoString(1, "hi")); got != "0a026869" {
		t.Fatalf("ProtoString(1, \"hi\") = %s, want 0a026869", got)
	}
	pf := ProtoFloat(3, 1.5)
	if len(pf) != 5 || pf[0] != (3<<3)|5 {
		t.Fatalf("ProtoFloat(3, 1.5) = %x, unexpected shape", pf)
	}
	if bits := uint32(pf[1]) | uint32(pf[2])<<8 | uint32(pf[3])<<16 | uint32(pf[4])<<24; math.Float32frombits(bits) != 1.5 {
		t.Fatalf("ProtoFloat decoded %v, want 1.5", math.Float32frombits(bits))
	}
}

func TestPrimHelpersAndConstants(t *testing.T) {
	if got := Ror32(0x12345678, 0); got != 0x12345678 {
		t.Fatalf("Ror32(0) = %x", got)
	}
	if got := Ror32(0x12345678, 8); got != 0x78123456 {
		t.Fatalf("Ror32(8) = %x, want 78123456", got)
	}
	if got := Concat([]byte("ab"), nil, []byte("cd")); !bytes.Equal(got, []byte("abcd")) {
		t.Fatalf("Concat = %q, want abcd", got)
	}
	if got := XORBytes([]byte{0x0f, 0xf0, 0xaa}, []byte{0xff, 0x0f}); !bytes.Equal(got, []byte{0xf0, 0xff, 0x55}) {
		t.Fatalf("XORBytes = %x", got)
	}
	if got := MustB64("aGVsbG8="); string(got) != "hello" {
		t.Fatalf("MustB64 = %q", got)
	}
	if len(SBox()) != 1024 {
		t.Fatalf("len(SBox()) = %d, want 1024", len(SBox()))
	}
	if len(MedusaAESKey()) != 16 || len(MedusaAESIV()) != 16 {
		t.Fatalf("unexpected Medusa AES key/iv lengths: %d/%d", len(MedusaAESKey()), len(MedusaAESIV()))
	}
	data := []byte("0123456789abcdef")
	if GetIV(1, data) != GetIV(1, data) {
		t.Fatal("GetIV must be deterministic")
	}
	if SumMD5(data) != SumMD5(data) {
		t.Fatal("SumMD5 must be deterministic")
	}
}

func TestAESV3AndF13Determinism(t *testing.T) {
	key := MedusaAESKey()
	iv := MedusaAESIV()
	plain := make([]byte, 256)
	for i := range plain {
		plain[i] = byte(i)
	}
	for kh := uint32(0); kh < 4; kh++ {
		c := NewAESV3(key, kh)
		enc1 := c.Encrypt(plain, iv)
		enc2 := c.Encrypt(plain, iv)
		if !bytes.Equal(enc1, enc2) {
			t.Fatalf("AESV3.Encrypt(kh=%d) not deterministic", kh)
		}
		if len(enc1) != len(plain)+1 || bytes.Equal(enc1[1:], plain) {
			t.Fatalf("AESV3.Encrypt(kh=%d) invalid output len=%d", kh, len(enc1))
		}
	}

	block := make([]byte, 64)
	for i := range block {
		block[i] = byte(i)
	}
	words := ExpandWords(block)
	if len(words) != 128 {
		t.Fatalf("len(ExpandWords) = %d, want 128", len(words))
	}
	rounds := [11]uint32{64, 3, 0, 4, 5, 6, 1, 2, 7, 3, 0}
	s1 := MixRounds(append([]uint32{}, Branch0Init[:]...), rounds, words, Branch0TT[:], 0)
	s2 := MixRounds(append([]uint32{}, Branch0Init[:]...), rounds, words, Branch0TT[:], 0)
	if len(s1) != 8 {
		t.Fatalf("len(MixRounds) = %d, want 8", len(s1))
	}
	for i := range s1 {
		if s1[i] != s2[i] {
			t.Fatalf("MixRounds[%d] not deterministic", i)
		}
	}
	ent := DrawEntropy(1700000000123)
	if ent.NowSecs != 1700000000 {
		t.Fatalf("DrawEntropy.NowSecs = %d, want 1700000000", ent.NowSecs)
	}
	if ent.EnvLaunch < 100 || ent.EnvLaunch > 120 || ent.EnvPID < 10001 || ent.EnvPID > 12000 {
		t.Fatalf("DrawEntropy bounds unexpected: %+v", ent)
	}
}
