package urlnorm

import "testing"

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
