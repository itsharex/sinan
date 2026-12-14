package hostupdate

import "testing"

func TestMatchingInstallRoot(t *testing.T) {
	cases := []struct {
		target   string
		location string
		want     bool
	}{
		{`C:\Users\Alice\AppData\Local\Programs\Sinan\app`, `C:\Users\Alice\AppData\Local\Programs\Sinan\`, true},
		{`C:\Users\Alice\AppData\Local\Programs\Sinan\APP`, `c:\users\alice\appdata\local\programs\sinan`, true},
		{`C:/Users/Alice/AppData/Local/Programs/Sinan/app/`, `C:\Users\Alice\AppData\Local\Programs\Sinan\`, true},
		{`D:\Portable\Sinan-win32-x64`, `C:\Users\Alice\AppData\Local\Programs\Sinan\`, false},
		{`C:\Users\Alice\AppData\Local\Programs\Sinan`, `C:\Users\Alice\AppData\Local\Programs\Sinan\`, false},
		{`C:\Users\Alice\AppData\Local\Programs\Sinan\other`, `C:\Users\Alice\AppData\Local\Programs\Sinan\`, false},
		{``, `C:\Users\Alice\AppData\Local\Programs\Sinan\`, false},
		{`C:\Users\Alice\AppData\Local\Programs\Sinan\app`, ``, false},
	}
	for _, tc := range cases {
		if got := matchingInstallRoot(tc.target, tc.location); got != tc.want {
			t.Fatalf("matchingInstallRoot(%q, %q) = %v, want %v", tc.target, tc.location, got, tc.want)
		}
	}
}
