package bdprim

import (
	"encoding/hex"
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
}
