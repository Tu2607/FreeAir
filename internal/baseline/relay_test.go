package baseline

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestRelayForwardsAndDropsConfiguredDatagram(t *testing.T) {
	host, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	r, err := NewRelay(RelayConfig{QueueBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.SetHostAddr(host.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	client, err := net.DialUDP("udp4", nil, r.ClientAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(time.Second))
	if _, err = client.Write([]byte("first")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 32)
	n, _, err := host.ReadFromUDP(b)
	if err != nil || string(b[:n]) != "first" {
		t.Fatalf("host got %q: %v", b[:n], err)
	}
	r.SetFault(Fault{DropFinal: true})
	if _, err = host.WriteToUDP([]byte("lost"), r.ClientAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Read(b); err == nil {
		t.Fatal("expected client read deadline after intentional drop")
	}
	s := r.Stats()
	if s.DroppedDatagrams != 1 || s.DroppedPayloadLength != 4 {
		t.Fatalf("unexpected relay stats: %+v", s)
	}
}

func TestCompareQlogPacketAndStreamRecovery(t *testing.T) {
	sent := "\x1e{\"name\":\"transport:packet_sent\",\"data\":{\"header\":{\"packet_type\":\"1RTT\",\"packet_number\":4},\"frames\":[{\"frame_type\":\"stream\",\"stream_id\":8,\"offset\":100,\"length\":20}]}}\n" +
		"\x1e{\"name\":\"transport:packet_sent\",\"data\":{\"header\":{\"packet_type\":\"1RTT\",\"packet_number\":5},\"frames\":[{\"frame_type\":\"stream\",\"stream_id\":8,\"offset\":100,\"length\":20}]}}\n"
	received := "\x1e{\"name\":\"transport:packet_received\",\"data\":{\"header\":{\"packet_type\":\"1RTT\",\"packet_number\":5},\"frames\":[{\"frame_type\":\"stream\",\"stream_id\":8,\"offset\":100,\"length\":20}]}}\n"
	c, err := CompareQlog(strings.NewReader(sent), strings.NewReader(received))
	if err != nil {
		t.Fatal(err)
	}
	if c.SentPackets != 2 || c.ReceivedPackets != 1 || len(c.MissingPacketNumbers) != 1 || c.MissingPacketNumbers[0] != "1RTT:4" || len(c.DroppedStreamRanges) != 1 || c.DroppedStreamRanges[0] != (StreamRange{StreamID: 8, Start: 100, End: 120}) || len(c.MissingStreamRanges) != 0 {
		t.Fatalf("expected missing packet with repaired stream data: %+v", c)
	}
}
