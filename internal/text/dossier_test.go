package text

import (
	"testing"

	"github.com/hamwynp/nscli/internal/model"
)

func TestSameRowsBecomeOne(t *testing.T) {
	d := model.Dossier{Host: "a.com",
		Addresses: []model.Address{{IP: "1.0.0.1", AS: 1, Owner: "X"}, {IP: "1.0.0.2", AS: 1, Owner: "X"}, {IP: "2.0.0.1", AS: 2, Owner: "Y", RPKI: "invalid_asn"}},
		Records:   []model.Record{{Type: "A", Name: "a.com", Value: "1.0.0.1", TTL: 60}, {Type: "A", Name: "a.com", Value: "1.0.0.2", TTL: 60}, {Type: "MX", Name: "a.com", Value: "1 m.a.com.", TTL: 60}, {Type: "TXT", Name: "_dmarc.a.com", Value: "v", TTL: 60}},
	}
	l := Dossier(d, 1_800_000_000)
	if len(l) != 2 || len(l[0].Rows) != 2 || l[0].Rows[0].Value != "1.0.0.1, 1.0.0.2" || l[0].Rows[1].State != model.Bad {
		t.Errorf("%+v", l[0])
	}
	if r := l[1].Rows; len(r) != 3 || r[0].Value != "1.0.0.1, 1.0.0.2" || r[1].Value != "1 m.a.com" || r[2].Name != "TXT _dmarc.a.com" {
		t.Errorf("%+v", r)
	}
}
