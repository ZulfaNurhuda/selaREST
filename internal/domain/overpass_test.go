package domain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFacilityTypeClassification(t *testing.T) {
	cases := []struct {
		name string
		tags map[string]string
		want string
	}{
		{"Puskesmas Dago", map[string]string{"amenity": "clinic"}, "puskesmas"},
		{"RS Hasan Sadikin", map[string]string{"amenity": "hospital"}, "hospital"},
		{"Klinik Sehat", map[string]string{"healthcare": "clinic"}, "clinic"},
		{"Dr. Budi", map[string]string{"amenity": "doctors"}, "doctor"},
	}
	for _, c := range cases {
		typ, ok := FacilityType(c.tags, c.name)
		if !ok || typ != c.want {
			t.Fatalf("%s: type=%q ok=%v, mau %q", c.name, typ, ok, c.want)
		}
	}
	if _, ok := FacilityType(map[string]string{}, "Toko Obat"); ok {
		t.Fatal("tag yang tidak cocok apa pun tidak boleh dianggap faskes")
	}
}

func TestHasEmergencyUnitAssumesHospital(t *testing.T) {
	if !HasEmergencyUnit(false, "hospital") {
		t.Fatal("rumah sakit tanpa tag emergency tetap dianggap punya unit gawat darurat")
	}
	if HasEmergencyUnit(false, "clinic") {
		t.Fatal("klinik tanpa tag emergency tidak boleh dianggap punya unit gawat darurat")
	}
	if !HasEmergencyUnit(true, "clinic") {
		t.Fatal("tag emergency=yes harus dihormati terlepas dari jenis faskes")
	}
}

func TestOpenNow24h(t *testing.T) {
	if v := OpenNow24h("24/7"); v == nil || !*v {
		t.Fatal("24/7 harus menghasilkan true")
	}
	if v := OpenNow24h("Mo-Sa 08:00-16:00"); v != nil {
		t.Fatal("jam buka selain 24/7 harus nil (tidak diketahui), bukan false")
	}
}

func TestOverpassClientFetchCellParsesNodeAndCenter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"elements":[
			{"type":"node","id":1,"lat":-6.9,"lon":107.6,"tags":{"name":"Puskesmas X","amenity":"clinic"}},
			{"type":"way","id":2,"center":{"lat":-6.91,"lon":107.61},"tags":{"name":"RS Y","amenity":"hospital","emergency":"yes"}},
			{"type":"node","id":3,"lat":-6.92,"lon":107.62,"tags":{"amenity":"clinic"}}
		]}`))
	}))
	defer srv.Close()

	c := NewOverpassClient(srv.URL, "test-agent")
	facilities, err := c.FetchCell(context.Background(), -7, 107, -6, 108)
	if err != nil {
		t.Fatal(err)
	}
	if len(facilities) != 2 {
		t.Fatalf("elemen tanpa nama harus dilewati: dapat %d, mau 2", len(facilities))
	}
	if facilities[0].OSMID != "node/1" || facilities[1].OSMID != "way/2" {
		t.Fatalf("id osm salah: %+v", facilities)
	}
	if facilities[1].Lat != -6.91 || facilities[1].Lon != 107.61 {
		t.Fatalf("koordinat dari center tidak terbaca: %+v", facilities[1])
	}
	if !facilities[1].HasEmergency {
		t.Fatal("tag emergency=yes harus terbaca")
	}
}

func TestWeatherClientCachesResult(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"elevation":1200,"daily":{"temperature_2m_max":[31],"precipitation_probability_max":[70]}}`))
	}))
	defer srv.Close()

	c := NewWeatherClient(srv.URL, "test-agent", time.Hour)
	w1, err := c.Forecast(context.Background(), -6.9, 107.6, "2026-11-25")
	if err != nil {
		t.Fatal(err)
	}
	if *w1.TempMaxC != 31 || *w1.RainProbPct != 70 || *w1.ElevationM != 1200 {
		t.Fatalf("hasil parsing salah: %+v", w1)
	}
	if _, err := c.Forecast(context.Background(), -6.9, 107.6, "2026-11-25"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("permintaan kedua untuk kunci sama harus dari cache, tapi server dipanggil %d kali", calls)
	}
}

func TestRoutingClientParsesDuration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"routes":[{"duration":725}]}`))
	}))
	defer srv.Close()

	c := NewRoutingClient(srv.URL, "test-agent")
	eta, err := c.ETAMinutes(context.Background(), -6.9, 107.6, -6.91, 107.61)
	if err != nil {
		t.Fatal(err)
	}
	if eta != 12 {
		t.Fatalf("725 detik harus dibulatkan ke 12 menit, dapat %d", eta)
	}
}
