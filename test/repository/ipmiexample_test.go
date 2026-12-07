//go:build request_type_ipmi

package repository

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/exporter"
	"github.com/eenchev/prometheus-universal-exporter/internal/ipmitest"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// examples/ipmi writes a BMC's series as ipmi_exporter does, in a build
// with the type: each temperature, fan, voltage and current sensor's value
// and state, by its number and name, every other threshold sensor's by its
// type too, the DCMI power draw, the chassis's power and fault states, the
// BMC's firmware and maker, and the event log's fill. A sensor without a
// reading writes no series, and no rule of it fails; nor does one on a BMC
// without DCMI, whose power series is left out.
func TestTheIPMIExampleWritesIPMIExportersSeries(t *testing.T) {
	raw, err := os.ReadFile("examples/ipmi/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	password := testutil.WriteFile(t, "password", "secret\n")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), "/etc/exporter/ipmi-password", password, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	bmc := ipmitest.Start(t)
	bmc.AddRecords(
		ipmitest.FullRecord(ipmitest.Sensor{ID: 1, Number: 1, Type: 0x01, Reading: 0x01, Unit: 1, M: 1, Name: "CPU Temp"}),
		ipmitest.FullRecord(ipmitest.Sensor{ID: 2, Number: 2, Type: 0x04, Reading: 0x01, Unit: 18, M: 75, Name: "Fan1"}),
		ipmitest.FullRecord(ipmitest.Sensor{ID: 3, Number: 3, Type: 0x02, Reading: 0x01, Unit: 4, M: 6, K2: -2, Name: "12V"}),
		ipmitest.FullRecord(ipmitest.Sensor{ID: 4, Number: 4, Type: 0x03, Reading: 0x01, Unit: 5, M: 1, K2: -1, Name: "PSU1 Current"}),
		ipmitest.FullRecord(ipmitest.Sensor{ID: 5, Number: 5, Type: 0x09, Reading: 0x01, Unit: 6, M: 2, Name: "Pwr Consumption"}),
		ipmitest.FullRecord(ipmitest.Sensor{ID: 6, Number: 6, Type: 0x08, Reading: 0x6f, Name: "PSU Status"}),
		ipmitest.FullRecord(ipmitest.Sensor{ID: 7, Number: 7, Type: 0x01, Reading: 0x01, Unit: 1, M: 1, Name: "Inlet Temp"}),
	)
	power := []byte{0xdc}
	for _, watts := range []uint16{230, 100, 300, 180} {
		power = binary.LittleEndian.AppendUint16(power, watts)
	}
	power = append(binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(power, 0), 1000), 0x40)
	bmc.Edit(func(b *ipmitest.BMC) {
		b.Readings = map[byte][]byte{1: {45, 0xc0, 0}, 2: {80, 0xc0, 0}, 3: {200, 0xc0, 0x08}, 4: {15, 0xc0, 0}, 5: {115, 0xc0, 0}, 6: {0, 0xc0, 1}}
		b.Power = power
	})
	exp := exporter.NewServer(config.NewManager(cfg, path, testutil.QuietLogger(t)), "python3", testutil.QuietLogger(t))
	probe := func() string {
		t.Helper()
		recorder := httptest.NewRecorder()
		exp.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/probe?collector=ipmi&target="+bmc.Addr, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%d %s", recorder.Code, recorder.Body)
		}
		return recorder.Body.String()
	}
	body := probe()
	for _, want := range []string{
		`ipmi_temperature_celsius{id="1",name="CPU Temp"} 45`, `ipmi_temperature_state{id="1",name="CPU Temp"} 0`,
		`ipmi_fan_speed_rpm{id="2",name="Fan1"} 6000`, `ipmi_fan_speed_state{id="2",name="Fan1"} 0`,
		`ipmi_voltage_volts{id="3",name="12V"} 12`, `ipmi_voltage_state{id="3",name="12V"} 1`,
		`ipmi_current_amperes{id="4",name="PSU1 Current"} 1.5`,
		`ipmi_sensor_value{id="5",name="Pwr Consumption",type="power_unit"} 230`, `ipmi_sensor_state{id="5",name="Pwr Consumption",type="power_unit"} 0`,
		"ipmi_dcmi_power_consumption_watts 230",
		"ipmi_chassis_power_state 1", "ipmi_chassis_drive_fault_state 1", "ipmi_chassis_cooling_fault_state 1",
		`ipmi_bmc_info{firmware_revision="3.45",manufacturer_id="674"} 1`,
		"ipmi_sel_logs_count 12", "ipmi_sel_free_space_bytes 4096",
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
	for _, absent := range []string{"Inlet Temp", "PSU Status", "rule_failures"} {
		if strings.Contains(body, absent) {
			t.Errorf("%q in\n%s", absent, body)
		}
	}
	bmc.Edit(func(b *ipmitest.BMC) { b.Power = nil })
	if body := probe(); strings.Contains(body, "ipmi_dcmi_power_consumption_watts") || strings.Contains(body, "rule_failures") || !strings.Contains(body, "ipmi_sel_logs_count 12\n") {
		t.Errorf("without DCMI:\n%s", body)
	}
}
