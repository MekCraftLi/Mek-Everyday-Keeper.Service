package lanprobe

import (
	"context"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestExpandIPRange(t *testing.T) {
	got := ExpandIPRange("")
	want := []string{
		"192.168.2.140",
		"192.168.2.141",
		"192.168.2.142",
		"192.168.2.143",
		"192.168.2.144",
		"192.168.2.145",
		"192.168.2.146",
		"192.168.2.147",
		"192.168.2.148",
		"192.168.2.149",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default range = %v, want %v", got, want)
	}

	if off := ExpandIPRange("off"); off != nil {
		t.Fatalf("off = %v, want nil", off)
	}

	short := ExpandIPRange("192.168.10.141-143, 192.168.10.141, 192.168.10.148")
	wantShort := []string{"192.168.10.141", "192.168.10.142", "192.168.10.143", "192.168.10.148"}
	if !reflect.DeepEqual(short, wantShort) {
		t.Fatalf("short = %v, want %v", short, wantShort)
	}
}

func TestFilterRemaining(t *testing.T) {
	got := FilterRemaining(
		[]string{"192.168.10.140", "192.168.10.141", "192.168.10.142"},
		[]string{"192.168.10.141"},
	)
	want := []string{"192.168.10.140", "192.168.10.142"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FilterRemaining = %v, want %v", got, want)
	}
}

func TestProbeDirect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	got := ProbeDirect(context.Background(), []string{"127.0.0.1"}, port, 500*time.Millisecond)
	if !reflect.DeepEqual(got, []string{"127.0.0.1"}) {
		t.Fatalf("ProbeDirect = %v, want [127.0.0.1]", got)
	}
}
