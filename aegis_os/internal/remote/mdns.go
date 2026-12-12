package remote

import (
	"encoding/binary"
	"net"
	"strings"
)

const (
	mdnsAddr        = "224.0.0.251:5353"
	serviceTypeName = "_aegisremote._tcp.local."
	instanceName    = "AegisOS._aegisremote._tcp.local."
	hostFQDN        = "AegisOS.local."
	dnsSDMeta       = "_services._dns-sd._udp.local."
)

func encodeDNSName(name string) []byte {
	var out []byte
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if label == "" || len(label) > 63 {
			continue
		}
		out = append(out, byte(len(label)))
		out = append(out, label...)
	}
	out = append(out, 0)
	return out
}

func decodeDNSName(pkt []byte, off int) (string, int, bool) {
	var labels []string
	cur := off
	jumped := false
	origNext := off
	for steps := 0; steps < 64 && cur < len(pkt); steps++ {
		l := int(pkt[cur])
		if l == 0 {
			if !jumped {
				origNext = cur + 1
			}
			return strings.Join(labels, ".") + ".", origNext, true
		}
		if l&0xC0 == 0xC0 {
			if cur+1 >= len(pkt) {
				return "", 0, false
			}
			ptr := int(binary.BigEndian.Uint16(pkt[cur:cur+2]) & 0x3FFF)
			if !jumped {
				origNext = cur + 2
				jumped = true
			}
			cur = ptr
			continue
		}
		cur++
		if cur+l > len(pkt) {
			return "", 0, false
		}
		labels = append(labels, string(pkt[cur:cur+l]))
		cur += l
	}
	return "", 0, false
}

func appendRR(buf []byte, name string, rtype, rclass uint16, ttl uint32, rdata []byte) []byte {
	buf = append(buf, encodeDNSName(name)...)
	var tail [10]byte
	binary.BigEndian.PutUint16(tail[0:2], rtype)
	binary.BigEndian.PutUint16(tail[2:4], rclass)
	binary.BigEndian.PutUint32(tail[4:8], ttl)
	binary.BigEndian.PutUint16(tail[8:10], uint16(len(rdata)))
	buf = append(buf, tail[:]...)
	return append(buf, rdata...)
}

// BuildMDNSResponse builds a valid DNS-SD response packet for _aegisremote._tcp queries.
func BuildMDNSResponse(query []byte, ip net.IP, port int) ([]byte, bool) {
	if len(query) < 12 {
		return nil, false
	}
	flags := binary.BigEndian.Uint16(query[2:4])
	if flags&0x8000 != 0 {
		return nil, false // ignore responses
	}
	qdCount := int(binary.BigEndian.Uint16(query[4:6]))
	off := 12
	matched := false
	for i := 0; i < qdCount && off < len(query); i++ {
		qname, next, ok := decodeDNSName(query, off)
		if !ok || next+4 > len(query) {
			break
		}
		off = next + 4
		low := strings.ToLower(qname)
		if low == serviceTypeName || low == strings.ToLower(instanceName) ||
			low == strings.ToLower(hostFQDN) || low == dnsSDMeta {
			matched = true
		}
	}
	if !matched {
		return nil, false
	}
	return BuildMDNSAnnouncement(ip, port), true
}

// BuildMDNSAnnouncement constructs an unsolicited PTR/SRV/TXT/A mDNS packet.
func BuildMDNSAnnouncement(ip net.IP, port int) []byte {
	ip4 := ip.To4()
	if ip4 == nil {
		ip4 = net.IPv4(127, 0, 0, 1)
	}
	var pkt [12]byte
	binary.BigEndian.PutUint16(pkt[2:4], 0x8400) // response + authoritative
	binary.BigEndian.PutUint16(pkt[6:8], 4)      // 4 answer RRs
	out := pkt[:]

	// 1. PTR _aegisremote._tcp.local. -> AegisOS._aegisremote._tcp.local.
	out = appendRR(out, serviceTypeName, 12, 1, 120, encodeDNSName(instanceName))
	// 2. SRV AegisOS._aegisremote._tcp.local. -> port, AegisOS.local.
	var srvHdr [6]byte
	binary.BigEndian.PutUint16(srvHdr[4:6], uint16(port))
	srvData := append(srvHdr[:], encodeDNSName(hostFQDN)...)
	out = appendRR(out, instanceName, 33, 0x8001, 120, srvData)
	// 3. TXT AegisOS._aegisremote._tcp.local.
	out = appendRR(out, instanceName, 16, 0x8001, 120, []byte{0})
	// 4. A AegisOS.local. -> IPv4
	out = appendRR(out, hostFQDN, 1, 0x8001, 120, ip4)
	return out
}

// StartMDNSResponder launches a non-blocking mDNS responder on 224.0.0.251:5353.
func StartMDNSResponder(getIP func() net.IP, port int, stop <-chan struct{}) {
	addr, err := net.ResolveUDPAddr("udp4", mdnsAddr)
	if err != nil {
		return
	}
	conn, err := net.ListenMulticastUDP("udp4", nil, addr)
	if err != nil {
		return
	}
	// Initial announcement burst
	_, _ = conn.WriteToUDP(BuildMDNSAnnouncement(getIP(), port), addr)

	go func() {
		<-stop
		_ = conn.Close()
	}()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if resp, ok := BuildMDNSResponse(buf[:n], getIP(), port); ok {
				_, _ = conn.WriteToUDP(resp, addr)
			}
		}
	}()
}
