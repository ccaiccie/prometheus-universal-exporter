//go:build request_type_modbus

package exporter

import (
	"io"
	"net"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A modbus collector's probe gives the series its jq rules read from the
// document of the values, its label values filled from the probe; the verbose
// self-metrics label the scrape with modbus://host:port/unit and READ.
func TestAModbusCollectorProbe(t *testing.T) {
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		request := make([]byte, 12)
		for {
			if _, err := io.ReadFull(conn, request); err != nil {
				return
			}
			// Two registers, 0x0001 0x86A0: 100000 as a u32.
			_, _ = conn.Write([]byte{request[0], request[1], 0, 0, 0, 7, request[6], request[7], 4, 0x00, 0x01, 0x86, 0xA0})
		}
	})
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: meter
    request:
      type: modbus
      read:
        - name: energy
          table: input
          address: 72
          type: u32
    transform:
      type: jq
    metrics:
      - name: meter_energy_watt_hours_total
        type: counter
        expression: .energy
        labels:
          - name: site
            value: "{{param_site}}"
  - name: meterpy
    request:
      type: modbus
      read:
        - name: energy
          type: u32
    transform:
      type: python
      script: |
        metric(name="meter_energy_kwh", type="gauge", value=data["energy"] / 1000)
    metrics: []
`)
	checkTypeProbe(t, server, typeProbe{
		query:     "/probe?collector=meter&param_site=berlin&target=modbus://" + stub.Addr + "/3",
		series:    `meter_energy_watt_hours_total{site="berlin"} 100000`,
		refused:   "/probe?collector=meter&param_site=berlin&target=modbus://" + stub.Addr + "/300",
		refusedAs: "a unit that is none",
		scrape:    `http_exporter_scrapes_total{collector="meter",http_method="READ",url="modbus://` + stub.Addr + `/3"} 1`,
		counted:   []string{`http_exporter_modbus_reads_total{collector="meter"}`},
		present:   []string{`http_exporter_modbus_exceptions_total{collector="meter"}`},
	})
	// A python transform reads the document as data.
	checkPythonProbe(t, server, "/probe?collector=meterpy&target="+stub.Addr, "meter_energy_kwh 100")
}
