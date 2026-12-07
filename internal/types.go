package internal

// Snapshot is a full system state sample, sent over SSE and stored in history.
type Snapshot struct {
	Time      int64       `json:"time"` // unix millis
	Hostname  string      `json:"hostname"`
	UptimeSec float64     `json:"uptimeSec"`
	CPU       CPUStats    `json:"cpu"`
	Mem       MemStats    `json:"mem"`
	Disks     []DiskStats `json:"disks"`
	Net       []NetStats  `json:"net"`
	Temps     []Sensor    `json:"temps"`
	Fans      []Sensor    `json:"fans"`
	GPUs      []GPU       `json:"gpus"`
	Procs     []Proc      `json:"procs"`
	ProcCount int         `json:"procCount"`
	Listeners []Listener  `json:"listeners"`
}

type CPUStats struct {
	TotalPct float64   `json:"totalPct"`
	PerCore  []float64 `json:"perCore"`
	LoadAvg  []float64 `json:"loadAvg"`
	Cores    int       `json:"cores"`
	Model    string    `json:"model"`
	MhzAvg   float64   `json:"mhxAvg"` // average current clock across cores
	MhzMax   float64   `json:"mhzMax"` // highest current core clock
}

type MemStats struct {
	TotalMB     float64 `json:"totalMB"`
	AvailableMB float64 `json:"availableMB"`
	UsedMB      float64 `json:"usedMB"`
	CachedMB    float64 `json:"cachedMB"`
	SwapTotalMB float64 `json:"swapTotalMB"`
	SwapUsedMB  float64 `json:"swapUsedMB"`
}

type DiskStats struct {
	Name     string  `json:"name"`
	Mount    string  `json:"mount"`
	FSType   string  `json:"fsType"`
	SizeGB   float64 `json:"sizeGB"`
	UsedGB   float64 `json:"usedGB"`
	UsedPct  float64 `json:"usedPct"`
	WriteMBs float64 `json:"writeMBs"` // approx write rate, from used-space delta
}

type NetStats struct {
	Name    string  `json:"name"`
	RxPS    float64 `json:"rxPS"` // bytes/sec
	TxPS    float64 `json:"txPS"`
	RxTotal uint64  `json:"rxTotal"`
	TxTotal uint64  `json:"txTotal"`
}

type Sensor struct {
	Name  string  `json:"name"`
	Chip  string  `json:"chip"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	Max   float64 `json:"max,omitempty"`
}

type GPU struct {
	Index       int     `json:"index"`
	Name        string  `json:"name"`
	Vendor      string  `json:"vendor"` // nvidia | amd
	UtilPct     float64 `json:"utilPct"`
	MemUtilPct  float64 `json:"memUtilPct"`
	MemUsedMB   float64 `json:"memUsedMB"`
	MemTotalMB  float64 `json:"memTotalMB"`
	TempC       float64 `json:"tempC"`
	FanPct      float64 `json:"fanPct"` // percent, -1 if unknown
	FanRPM      float64 `json:"fanRpm"` // rpm, -1 if unknown
	PowerW      float64 `json:"powerW"` // watts, -1 if unknown
	PowerLimitW float64 `json:"powerLimitW"`
}

type Proc struct {
	PID     int     `json:"pid"`
	Name    string  `json:"name"`
	State   string  `json:"state"`
	CPUPct  float64 `json:"cpuPct"` // percent of one core
	MemMB   float64 `json:"memMB"`
	Threads int     `json:"threads"`
}
