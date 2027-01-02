package ehentai

import "testing"

func TestExtractAuthCookies(t *testing.T) {
	cases := []struct {
		name       string
		input      string
		wantID     string
		wantHash   string
		wantIgneous string
	}{
		{
			name:       "full browser e-hentai cookie with star, hath_perks and cf_clearance",
			input:      `ipb_member_id=1234567; ipb_pass_hash=0123456789abcdef0123456789abcdef; sk=abc123; star=1234567890ab; hath_perks=m1.m2.m3-12345678; cf_clearance=verylongtoken.with-chars_123; event=1234567890`,
			wantID:     "1234567",
			wantHash:   "0123456789abcdef0123456789abcdef",
			wantIgneous: "",
		},
		{
			name:       "full exhentai cookie with Cookie prefix and igneous",
			input:      "Cookie: ipb_member_id=7654321; ipb_pass_hash=fedcba9876543210fedcba9876543210; star=abc; igneous=abc123def456",
			wantID:     "7654321",
			wantHash:   "fedcba9876543210fedcba9876543210",
			wantIgneous: "abc123def456",
		},
		{
			name:       "multiline with invalid chars in unrelated cookie",
			input:      "ipb_member_id=111222\nweird_cookie=\"hello, world\"\nipb_pass_hash=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\nigneous=xyz789",
			wantID:     "111222",
			wantHash:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			wantIgneous: "xyz789",
		},
		{
			name:       "Cookie-Editor JSON array",
			input:      `[{"name":"ipb_member_id","value":"999888"},{"name":"ipb_pass_hash","value":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},{"name":"igneous","value":"mystery"}]`,
			wantID:     "999888",
			wantHash:   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			wantIgneous: "",
		},
		{
			name:       "Netscape tab-separated cookies.txt",
			input:      ".e-hentai.org\tTRUE\t/\tTRUE\t0\tipb_member_id\t555666\n.e-hentai.org\tTRUE\t/\tTRUE\t0\tipb_pass_hash\tcccccccccccccccccccccccccccccccc\n",
			wantID:     "555666",
			wantHash:   "cccccccccccccccccccccccccccccccc",
			wantIgneous: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, hash, ig := ExtractAuthCookies(tc.input)
			if id != tc.wantID || hash != tc.wantHash || ig != tc.wantIgneous {
				t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", id, hash, ig, tc.wantID, tc.wantHash, tc.wantIgneous)
			}
		})
	}
}
