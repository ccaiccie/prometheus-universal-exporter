//go:build request_type_solarmanv5

package exporter

import (
	"encoding/binary"
	"io"
	"net"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/modbusregs"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// solarmanFrame is a Solarman V5 answer of the logger 2712345678 to the
// request of sequence, carrying rtu, the inverter's RTU answer.
func solarmanFrame(sequence byte, rtu []byte) []byte {
	payload := append([]byte{0x02, 0x01}, make([]byte, 12)...)
	payload = append(payload, rtu...)
	f := []byte{0xa5}
	f = binary.LittleEndian.AppendUint16(f, uint16(len(payload))) // #nosec G115 -- a test's
	f = append(f, 0x10, 0x15, sequence, 0)
	f = binary.LittleEndian.AppendUint32(f, 2712345678)
	f = append(f, payload...)
	var sum byte
	for _, b := range f[1:] {
		sum += b
	}
	return append(f, sum, 0x15)
}

// A solarmanv5 collector's probe gives the series its jq rules read from
// the document of the values, its label values filled from the probe; the
// per-request self-metrics label the scrape with
// solarmanv5://host:port/serial/unit and READ, and its reads are counted.
func TestASolarmanV5CollectorProbe(t *testing.T) {
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		for {
			// A read's request: an 11-byte header, a 15-byte payload head,
			// an 8-byte RTU frame, the checksum and the end.
			request := make([]byte, 36)
			if _, err := io.ReadFull(conn, request); err != nil {
				return
			}
			// Two registers, 0x0001 0x86A0: 100000 as a u32.
			rtu := []byte{request[26], request[27], 4, 0x00, 0x01, 0x86, 0xA0}
			rtu = modbusregs.AppendCRC(rtu)
			_, _ = conn.Write(solarmanFrame(request[5], rtu))
		}
	})
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: inverter
    request:
      type: solarmanv5
      read:
        - name: energy
          address: 534
          type: u32
    transform:
      type: jq
    metrics:
      - name: inverter_energy_watt_hours_total
        type: counter
        expression: .energy
        labels:
          - name: site
            value: "{{param_site}}"
  - name: inverterpy
    request:
      type: solarmanv5
      read:
        - name: energy
          type: u32
    transform:
      type: python
      script: |
        metric(name="inverter_energy_kwh", type="gauge", value=data["energy"] / 1000)
    metrics: []
`)
	checkTypeProbe(t, server, typeProbe{
		query:     "/probe?collector=inverter&param_site=home&target=" + stub.Addr + "/2712345678",
		series:    `inverter_energy_watt_hours_total{site="home"} 100000`,
		refused:   "/probe?collector=inverter&param_site=home&target=" + stub.Addr,
		refusedAs: "a target without the logger's serial number",
		scrape:    `http_exporter_scrapes_total{collector="inverter",http_method="READ",url="solarmanv5://` + stub.Addr + `/2712345678/1"} 1`,
		counted:   []string{`http_exporter_solarmanv5_reads_total{collector="inverter"}`},
		present:   []string{`http_exporter_solarmanv5_exceptions_total{collector="inverter"}`, `http_exporter_solarmanv5_no_answers_total{collector="inverter"}`},
	})
	// A python transform reads the document as data.
	checkPythonProbe(t, server, "/probe?collector=inverterpy&target="+stub.Addr+"/2712345678", "inverter_energy_kwh 100")
}
