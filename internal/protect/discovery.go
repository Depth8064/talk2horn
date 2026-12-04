package protect

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Console struct {
	Address string
	Name    string
	Model   string
}

func FindConsoles(ctx context.Context) ([]Console, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list local discovery interfaces: %w", err)
	}
	var targets []*net.UDPAddr
	seen := make(map[string]bool)
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			return nil, fmt.Errorf("list local discovery addresses: %w", err)
		}
		for _, address := range addresses {
			network, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := network.IP.To4()
			ones, bits := network.Mask.Size()
			if ip == nil || !ip.IsGlobalUnicast() || bits != 32 || ones < 1 || ones > 30 {
				continue
			}
			broadcast := make(net.IP, net.IPv4len)
			for i := range broadcast {
				broadcast[i] = ip[i] | ^network.Mask[i]
			}
			if !seen[broadcast.String()] {
				seen[broadcast.String()] = true
				targets = append(targets, &net.UDPAddr{IP: broadcast, Port: 10001})
			}
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("no IPv4 broadcast network is available for console discovery; enter the console address manually")
	}
	// Some Protect consoles use the UniFi discovery multicast group.
	targets = append(targets, &net.UDPAddr{IP: net.IPv4(233, 89, 188, 1), Port: 10001})
	return queryConsoles(ctx, targets)
}

func queryConsoles(ctx context.Context, targets []*net.UDPAddr) ([]Console, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	connection, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return nil, fmt.Errorf("open local console discovery socket: %w", err)
	}
	defer connection.Close()
	stop := context.AfterFunc(ctx, func() { connection.Close() })
	defer stop()
	deadline := time.Now().Add(3 * time.Second)
	if parent, ok := ctx.Deadline(); ok && parent.Before(deadline) {
		deadline = parent
	}
	if err := connection.SetDeadline(deadline); err != nil {
		return nil, fmt.Errorf("set console discovery deadline: %w", err)
	}
	var warnings []error
	sent := false
	for _, target := range targets {
		if _, err := connection.WriteToUDP([]byte{1, 0, 0, 0}, target); err != nil {
			warnings = append(warnings, fmt.Errorf("send local console discovery probe: %w", err))
		} else {
			sent = true
		}
	}
	if !sent {
		return nil, errors.Join(warnings...)
	}
	var consoles []Console
	seen := make(map[string]bool)
	buffer := make([]byte, 4096)
	for packets := 0; ; packets++ {
		if packets == 1024 {
			warnings = append(warnings, errors.New("console discovery reply limit reached; results may be incomplete"))
			break
		}
		n, peer, err := connection.ReadFromUDP(buffer)
		if err != nil {
			if ctx.Err() != nil {
				warnings = append(warnings, ctx.Err())
			} else if !errors.Is(err, os.ErrDeadlineExceeded) {
				warnings = append(warnings, fmt.Errorf("read local console discovery reply: %w", err))
			}
			break
		}
		console, err := parseConsole(buffer[:n], peer.IP)
		if err != nil {
			if len(warnings) == 0 {
				warnings = append(warnings, errors.New("received an invalid console discovery reply; results may be incomplete"))
			}
			continue
		}
		if console.Model == "" || seen[console.Address] {
			continue
		}
		seen[console.Address] = true
		consoles = append(consoles, console)
		if len(consoles) == 128 {
			warnings = append(warnings, errors.New("console discovery result limit reached; results may be incomplete"))
			break
		}
	}
	sort.Slice(consoles, func(i, j int) bool { return consoles[i].Address < consoles[j].Address })
	return consoles, errors.Join(warnings...)
}

func parseConsole(packet []byte, peer net.IP) (Console, error) {
	if len(packet) < 4 || (packet[0] != 1 && packet[0] != 2) ||
		packet[1] != 0 || int(binary.BigEndian.Uint16(packet[2:4])) != len(packet)-4 ||
		peer.To4() == nil || !peer.IsGlobalUnicast() {
		return Console{}, errors.New("invalid UniFi discovery header or source")
	}
	console := Console{Address: peer.String()}
	for remaining := packet[4:]; len(remaining) > 0; {
		if len(remaining) < 3 {
			return Console{}, errors.New("truncated UniFi discovery field")
		}
		tag := remaining[0]
		size := int(binary.BigEndian.Uint16(remaining[1:3]))
		if size > len(remaining)-3 {
			return Console{}, errors.New("truncated UniFi discovery value")
		}
		value := remaining[3 : 3+size]
		remaining = remaining[3+size:]
		if tag != 0x0b && tag != 0x0c && tag != 0x14 && tag != 0x15 {
			continue
		}
		if len(value) > 256 || !utf8.Valid(value) || strings.ContainsFunc(string(value), unicode.IsControl) {
			return Console{}, errors.New("invalid UniFi discovery text")
		}
		if tag == 0x0b {
			console.Name = string(value)
		} else if tag != 0x0c || console.Model == "" {
			console.Model = string(value)
		}
	}
	model := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(console.Model))
	for _, prefix := range []string{"UNVR", "UDM", "UDR", "UCK", "UCG"} {
		if strings.HasPrefix(model, prefix) {
			return console, nil
		}
	}
	return Console{}, nil
}
