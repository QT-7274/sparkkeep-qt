package urlnorm

import (
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "lowercase scheme host and strip fragment",
			in:   "HTTPS://Example.COM/Path/To/Page#section-2",
			want: "https://example.com/Path/To/Page",
		},
		{
			name: "strip default ports",
			in:   "https://example.com:443/a/b/",
			want: "https://example.com/a/b",
		},
		{
			name: "strip http default port and preserve root slash",
			in:   "http://example.com:80/",
			want: "http://example.com/",
		},
		{
			name: "keep non-default port",
			in:   "http://127.0.0.1:18080/api/v1/test/",
			want: "http://127.0.0.1:18080/api/v1/test",
		},
		{
			name: "strip tracking params and sort remaining",
			in:   "https://blog.example.com/post?utm_source=x&b=2&fbclid=abc&a=1&gclid=xyz&spm=1.2&igshid=99",
			want: "https://blog.example.com/post?a=1&b=2",
		},
		{
			name: "preserve wechat identifying params",
			in:   "https://mp.weixin.qq.com/s?__biz=MzA1&mid=2650&idx=1&sn=abcd1234&utm_source=wechat_session#rd",
			want: "https://mp.weixin.qq.com/s?__biz=MzA1&idx=1&mid=2650&sn=abcd1234",
		},
		{
			name: "empty and whitespace",
			in:   "   ",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Normalize(tc.in); got != tc.want {
				t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeCoverImageURL(t *testing.T) {
	tooLong := "https://example.com/" + strings.Repeat("a", MaxCoverImageURLLen)
	cases := []struct {
		name string
		raw  string
		base string
		want string
	}{
		{name: "https absolute", raw: "  https://cdn.example.com/hero.jpg?w=1200  ", want: "https://cdn.example.com/hero.jpg?w=1200"},
		{name: "http absolute uppercase scheme", raw: "HTTP://cdn.example.com/a.png", want: "http://cdn.example.com/a.png"},
		{name: "relative path with base", raw: "/images/hero.webp", base: "https://blog.example.com/posts/1", want: "https://blog.example.com/images/hero.webp"},
		{name: "protocol relative with base", raw: "//cdn.example.com/hero.jpg", base: "https://blog.example.com/posts/1", want: "https://cdn.example.com/hero.jpg"},
		{name: "relative without base rejected", raw: "/images/hero.webp", base: "", want: ""},
		{name: "protocol relative without base rejected", raw: "//cdn.example.com/hero.jpg", base: "", want: ""},
		{name: "data uri rejected", raw: "data:image/png;base64,iVBORw0KGgo=", base: "https://example.com", want: ""},
		{name: "javascript uri rejected", raw: "javascript:alert(1)", base: "https://example.com", want: ""},
		{name: "file uri rejected", raw: "file:///etc/passwd", base: "https://example.com", want: ""},
		{name: "empty host rejected", raw: "https:///path/to/img.png", want: ""},
		{name: "over 2048 rejected", raw: tooLong, want: ""},
		{name: "empty rejected", raw: "   ", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeCoverImageURL(tc.raw, tc.base); got != tc.want {
				t.Errorf("NormalizeCoverImageURL(%q, %q) = %q, want %q", tc.raw, tc.base, got, tc.want)
			}
		})
	}
}
