package protect

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"slices"
	"testing"
	"time"
)

func discoveryPacket(fields ...string) []byte {
	var payload []byte
	for i := 0; i < len(fields); i += 2 {
		payload = append(payload, fields[i][0])
		payload = binary.BigEndian.AppendUint16(payload, uint16(len(fields[i+1])))
		payload = append(payload, fields[i+1]...)
	}
	packet := binary.BigEndian.AppendUint16([]byte{1, 0}, uint16(len(payload)))
	return append(packet, payload...)
}

func TestParseConsoleReplies(t *testing.T) {
	valid := discoveryPacket("\x0b", "<script>console</script>", "\x14", "UNVR-Pro", "\x02", "ignored")
	truncatedField := []byte{1, 0, 0, 1, 0x14}
	truncatedValue := []byte{1, 0, 0, 4, 0x14, 0, 2, 'U'}
	for _, test := range []struct {
		name    string
		packet  []byte
		peer    string
		wantErr bool
		want    bool
	}{
		{"UNVR-Pro", valid, "192.168.10.5", false, true},
		{"other UniFi hardware", discoveryPacket("\x14", "UAP-AC-Pro"), "192.168.10.6", false, false},
		{"unknown fields", discoveryPacket("\xff", "unknown", "\x15", "UDM-Pro"), "192.168.10.7", false, true},
		{"short header", []byte{1}, "192.168.10.5", true, false},
		{"length mismatch", append(slices.Clone(valid), 0), "192.168.10.5", true, false},
		{"short field", truncatedField, "192.168.10.5", true, false},
		{"short value", truncatedValue, "192.168.10.5", true, false},
		{"control characters", discoveryPacket("\x0b", "bad\nname", "\x14", "UNVR"), "192.168.10.5", true, false},
		{"invalid source", valid, "224.0.0.1", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseConsole(test.packet, net.ParseIP(test.peer))
			if (err != nil) != test.wantErr {
				t.Fatalf("parse error = %v, wantErr %v", err, test.wantErr)
			}
			if (got.Model != "") != test.want {
				t.Fatalf("unexpected console: %+v", got)
			}
			if test.want && got.Address != test.peer {
				t.Fatalf("address did not come from reply source: %+v", got)
			}
		})
	}
}

func TestConsoleTargetsIncludeEachMulticastInterface(t *testing.T) {
	var targets []discoveryTarget
	for i := 1; i <= 2; i++ {
		iface := net.Interface{Index: i, Flags: net.FlagUp | net.FlagBroadcast | net.FlagMulticast}
		addresses := []net.Addr{
			&net.IPNet{IP: net.IPv4(192, 168, byte(i), 2), Mask: net.CIDRMask(24, 32)},
			&net.IPNet{IP: net.IPv4(192, 168, byte(i), 3), Mask: net.CIDRMask(24, 32)},
		}
		targets = append(targets, consoleTargets(iface, addresses)...)
	}
	if len(targets) != 4 {
		t.Fatalf("want one broadcast and multicast per interface, got %d", len(targets))
	}
	for i := 0; i < 2; i++ {
		broadcast, multicast := targets[2*i], targets[2*i+1]
		if !broadcast.address.IP.Equal(net.IPv4(192, 168, byte(i+1), 255)) ||
			!multicast.address.IP.Equal(net.IPv4(233, 89, 188, 1)) ||
			multicast.iface.Index != i+1 || broadcast.iface.Index != i+1 {
			t.Fatalf("wrong interface-specific discovery targets: %+v %+v", broadcast, multicast)
		}
	}
}

func TestConsoleDiscoveryUsesBoundedUDPProbe(t *testing.T) {
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		buffer := make([]byte, 32)
		n, source, err := peer.ReadFromUDP(buffer)
		if err == nil && !slices.Equal(buffer[:n], []byte{1, 0, 0, 0}) {
			err = errors.New("unexpected discovery probe")
		}
		if err == nil {
			packet := discoveryPacket("\x0b", "Test console", "\x14", "UNVR-Pro")
			for range 2 {
				if _, err = peer.WriteToUDP(packet, source); err != nil {
					break
				}
			}
		}
		done <- err
	}()
	// Loopback replies are not valid selectable consoles, even in this simulation.
	targets := []discoveryTarget{{address: peer.LocalAddr().(*net.UDPAddr)}}
	consoles, err := queryConsoles(context.Background(), targets)
	if err == nil || len(consoles) != 0 {
		t.Fatalf("accepted non-LAN console source: %+v, %v", consoles, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := queryConsoles(ctx, targets); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search error = %v", err)
	}
}
