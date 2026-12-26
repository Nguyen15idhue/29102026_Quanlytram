package quality

import (
	"context"
	"log"
	"math"
	"math/bits"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxTargetBuffer = 128 * 1024
	// Cột quality_samples.arp_delta_m là DECIMAL(8,3): tối đa 99999.999.
	// Giá trị ARP delta vượt ngưỡng (do dị thường/coordinate lỗi) từng làm cả
	// batch INSERT 60 s thất bại Error 1264; clamp để không mất mẫu.
	maxStoredARPDeltaM = 99999.999
)

type Options struct {
	QueueSize      int
	QueueBytes     int
	TargetTTL      time.Duration
	SampleInterval time.Duration
	StatsInterval  time.Duration
	EvalInterval   time.Duration
	AlertWindows   int
	// ResolveWindows là số cửa sổ OK liên tiếp cần trước khi đóng cảnh báo
	// (mặc định = AlertWindows; production đặt 6 để giảm flapping).
	ResolveWindows  int
	GapThreshold    time.Duration
	StaleAfter      time.Duration
	ResetAfter      time.Duration
	ScoreInterval   time.Duration
	BaselineWindow  int
	SampleWindowSec int
	// DetailInterval giới hạn tần suất tính sky plot và ghi nhận observation
	// chi tiết (satSignals/cellHistory/rms) cho mỗi target. Đếm frame/CRC và
	// satellite/cell vẫn chạy mọi epoch (Plan 20, D20-10).
	DetailInterval time.Duration
}

func DefaultOptions() Options {
	return Options{
		QueueSize:       2048,
		QueueBytes:      16 * 1024 * 1024,
		TargetTTL:       10 * time.Minute,
		SampleInterval:  60 * time.Second,
		StatsInterval:   10 * time.Second,
		EvalInterval:    5 * time.Second,
		AlertWindows:    3,
		ResolveWindows:  3,
		GapThreshold:    2 * time.Second,
		StaleAfter:      5 * time.Second,
		ResetAfter:      30 * time.Second,
		ScoreInterval:   5 * time.Second,
		BaselineWindow:  120,
		SampleWindowSec: 60,
		DetailInterval:  2 * time.Second,
	}
}

func (o Options) withDefaults() Options {
	defaults := DefaultOptions()
	if o.QueueSize <= 0 {
		o.QueueSize = defaults.QueueSize
	}
	if o.QueueBytes <= 0 {
		o.QueueBytes = defaults.QueueBytes
	}
	if o.TargetTTL <= 0 {
		o.TargetTTL = defaults.TargetTTL
	}
	if o.SampleInterval <= 0 {
		o.SampleInterval = defaults.SampleInterval
	}
	if o.StatsInterval <= 0 {
		o.StatsInterval = defaults.StatsInterval
	}
	if o.EvalInterval <= 0 {
		o.EvalInterval = defaults.EvalInterval
	}
	if o.AlertWindows <= 0 {
		o.AlertWindows = defaults.AlertWindows
	}
	if o.ResolveWindows <= 0 {
		o.ResolveWindows = o.AlertWindows
	}
	if o.GapThreshold <= 0 {
		o.GapThreshold = defaults.GapThreshold
	}
	if o.StaleAfter <= 0 {
		o.StaleAfter = defaults.StaleAfter
	}
	if o.ResetAfter <= 0 {
		o.ResetAfter = defaults.ResetAfter
	}
	if o.ScoreInterval <= 0 {
		o.ScoreInterval = defaults.ScoreInterval
	}
	if o.BaselineWindow <= 0 {
		o.BaselineWindow = defaults.BaselineWindow
	}
	if o.SampleWindowSec <= 0 {
		o.SampleWindowSec = defaults.SampleWindowSec
	}
	if o.DetailInterval < 0 {
		o.DetailInterval = defaults.DetailInterval
	}
	return o
}

type feedItem struct {
	target Target
	data   []byte
	at     time.Time
}

type rateBucket struct {
	frames uint64
	crc    uint64
	parse  uint64
}

type baselineObs struct {
	satellites int
	cells      int
}

type alertState struct {
	count    int
	okCount  int
	open     bool
	lastEmit time.Time
}

type sampleMark struct {
	frames  uint64
	bytes   uint64
	crc     uint64
	parse   uint64
	unknown uint64
	msm     uint64
	gaps    int
}

type cellHistory struct {
	divergence float64
	has        bool
}

type targetState struct {
	target Target

	buf     []byte
	frames  uint64
	bytes   uint64
	crc     uint64
	parse   uint64
	length  uint64
	unknown uint64
	msm     uint64

	messageTypes map[int]uint64
	dirtyTypes   map[int]uint64
	dirtyBytes   map[int]uint64

	satellites int
	signals    int
	cells      int
	satMasks   map[int]uint64
	sigMasks   map[int]uint32
	cellMasks  map[int]uint64
	cnrSum     float64
	cnrCount   int

	cellHistory      map[string]cellHistory
	cycleSlips       uint64
	codePhaseSamples uint64
	rmsWindow        []float64
	rmsWindowSum     float64
	observationCount uint64

	ephemerides map[string]*ephemeris
	satSignals  map[int]map[string]SignalObservation

	// Cache phần chi tiết cho API live (sky plot + CNR theo tín hiệu) và mốc
	// ghi nhận observation gần nhất (Plan 20, D20-10).
	detailAt          time.Time
	hasDetail         bool
	detailSignals     []SignalObservation
	detailSky         []SkyPlotPoint
	detailReason      string
	lastObservationAt time.Time

	score      int
	scoreParts ScoreParts
	scoreAt    time.Time
	hasScore   bool
	scoreAlert string
	// scoreState ghi trạng thái lúc tính điểm. Khi trạng thái đổi (đặc biệt
	// stale -> streaming), điểm cache 0 không còn đúng (D20-6).
	scoreState string

	has1005 bool
	has1006 bool
	has1007 bool
	has1008 bool
	has1033 bool

	hasStation      bool
	stationID       uint16
	hasFirstStation bool
	firstStationID  uint16

	hasARP      bool
	arpX        int64
	arpY        int64
	arpZ        int64
	arpDeltaM   float64
	hasARPDelta bool
	antenna     string

	lastFeedAt time.Time
	lastDataAt time.Time
	gaps       int

	recent []rateBucket
	base   []baselineObs

	alerts map[string]*alertState
	mark   sampleMark

	evalFrames uint64
	evalCRC    uint64
	evalParse  uint64
}

func newTargetState(target Target) *targetState {
	return &targetState{
		target:       target,
		messageTypes: make(map[int]uint64),
		dirtyTypes:   make(map[int]uint64),
		dirtyBytes:   make(map[int]uint64),
		satMasks:     make(map[int]uint64),
		sigMasks:     make(map[int]uint32),
		cellMasks:    make(map[int]uint64),
		cellHistory:  make(map[string]cellHistory),
		ephemerides:  make(map[string]*ephemeris),
		satSignals:   make(map[int]map[string]SignalObservation),
		alerts:       make(map[string]*alertState),
	}
}

type Analyzer struct {
	opts  Options
	store Store

	queue  chan feedItem
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu          sync.Mutex
	targets     map[string]*targetState
	dropped     uint64
	openAlerts  int
	started     bool
	queuedBytes atomic.Int64
	storeDrops  *AsyncStore
}

func NewAnalyzer(opts Options, store Store) *Analyzer {
	opts = opts.withDefaults()
	analyzer := &Analyzer{
		opts:    opts,
		store:   store,
		queue:   make(chan feedItem, opts.QueueSize),
		targets: make(map[string]*targetState),
	}
	if async, ok := store.(*AsyncStore); ok {
		analyzer.storeDrops = async
	}
	return analyzer
}

func (a *Analyzer) Feed(target Target, data []byte) {
	if len(data) == 0 {
		return
	}
	size := int64(len(data))
	if len(a.queue) >= cap(a.queue) || a.queuedBytes.Load()+size > int64(a.opts.QueueBytes) {
		a.mu.Lock()
		a.dropped++
		a.mu.Unlock()
		return
	}
	copied := append([]byte(nil), data...)
	select {
	case a.queue <- feedItem{target: target, data: copied, at: time.Now().UTC()}:
		a.queuedBytes.Add(size)
	default:
		a.mu.Lock()
		a.dropped++
		a.mu.Unlock()
	}
}

func (a *Analyzer) Run(ctx context.Context) {
	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return
	}
	a.started = true
	a.ctx, a.cancel = context.WithCancel(ctx)
	runCtx := a.ctx
	a.mu.Unlock()

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.consume(runCtx)
	}()

	sweepInterval := a.opts.TargetTTL / 2
	if sweepInterval < 500*time.Millisecond {
		sweepInterval = 500 * time.Millisecond
	}
	if sweepInterval > time.Minute {
		sweepInterval = time.Minute
	}

	evalTicker := time.NewTicker(a.opts.EvalInterval)
	statsTicker := time.NewTicker(a.opts.StatsInterval)
	sampleTicker := time.NewTicker(a.opts.SampleInterval)
	sweepTicker := time.NewTicker(sweepInterval)
	defer evalTicker.Stop()
	defer statsTicker.Stop()
	defer sampleTicker.Stop()
	defer sweepTicker.Stop()

	for {
		select {
		case <-runCtx.Done():
			a.Flush()
			return
		case <-evalTicker.C:
			a.evaluate(time.Now().UTC())
		case <-statsTicker.C:
			a.flushStats(time.Now().UTC())
		case <-sampleTicker.C:
			a.emitSamples(time.Now().UTC())
		case <-sweepTicker.C:
			a.sweepTargets(time.Now().UTC())
		}
	}
}

// Flush writes pending samples and hourly message stats. It is safe to call
// before the analyzer context is cancelled.
func (a *Analyzer) Flush() {
	now := time.Now().UTC()
	a.flushStats(now)
	a.emitSamples(now)
}

func (a *Analyzer) Shutdown() {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.wg.Wait()
}

func (a *Analyzer) consume(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case item := <-a.queue:
			a.queuedBytes.Add(-int64(len(item.data)))
			a.mu.Lock()
			state := a.targets[item.target.Key()]
			if state == nil {
				state = newTargetState(item.target)
				a.targets[item.target.Key()] = state
			}
			state.ingest(item.data, item.at, a.opts.GapThreshold, a.opts.ResetAfter, a.opts.DetailInterval)
			a.mu.Unlock()
		}
	}
}

func (a *Analyzer) sweepTargets(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, state := range a.targets {
		if !state.lastFeedAt.IsZero() && now.Sub(state.lastFeedAt) > a.opts.TargetTTL {
			// Plan 22: target hết TTL bị xoá khỏi RAM thì phải đóng các cảnh
			// báo đang mở của nó; trước đây alert mở treo vĩnh viễn tới restart.
			for code, alert := range state.alerts {
				if !alert.open {
					continue
				}
				alert.open = false
				if a.openAlerts > 0 {
					a.openAlerts--
				}
				if a.store != nil {
					a.store.ResolveAlert(context.Background(), state.target, code, now)
				}
			}
			delete(a.targets, key)
		}
	}
}

func (s *targetState) resetSession() {
	s.buf = nil
	s.frames = 0
	s.bytes = 0
	s.crc = 0
	s.parse = 0
	s.length = 0
	s.unknown = 0
	s.msm = 0
	s.messageTypes = make(map[int]uint64)
	s.dirtyTypes = make(map[int]uint64)
	s.dirtyBytes = make(map[int]uint64)
	s.satellites = 0
	s.signals = 0
	s.cells = 0
	s.satMasks = make(map[int]uint64)
	s.sigMasks = make(map[int]uint32)
	s.cellMasks = make(map[int]uint64)
	s.satSignals = make(map[int]map[string]SignalObservation)
	s.detailAt = time.Time{}
	s.hasDetail = false
	s.detailSignals = nil
	s.detailSky = nil
	s.detailReason = ""
	s.lastObservationAt = time.Time{}
	s.cnrSum = 0
	s.cnrCount = 0
	s.cellHistory = make(map[string]cellHistory)
	s.cycleSlips = 0
	s.codePhaseSamples = 0
	s.rmsWindow = nil
	s.rmsWindowSum = 0
	s.observationCount = 0
	s.gaps = 0
	s.recent = nil
	s.base = nil
	s.mark = sampleMark{}
	s.evalFrames = 0
	s.evalCRC = 0
	s.evalParse = 0
	s.score = 0
	s.scoreParts = ScoreParts{}
	s.scoreAt = time.Time{}
	s.hasScore = false
	s.scoreState = ""
}

func (s *targetState) ingest(data []byte, now time.Time, gapThreshold, resetAfter time.Duration, detailEvery ...time.Duration) {
	detail := DefaultOptions().DetailInterval
	if len(detailEvery) > 0 && detailEvery[0] >= 0 {
		detail = detailEvery[0]
	}
	if !s.lastFeedAt.IsZero() {
		gap := now.Sub(s.lastFeedAt)
		if gap > resetAfter {
			s.resetSession()
		} else if gap > gapThreshold {
			s.gaps++
		}
	}
	s.lastFeedAt = now
	s.lastDataAt = now
	s.bytes += uint64(len(data))
	s.buf = append(s.buf, data...)
	if len(s.buf) > maxTargetBuffer {
		drop := len(s.buf) - maxTargetBuffer
		s.buf = append(s.buf[:0], s.buf[drop:]...)
		s.length++
		s.parse++
		s.evalParse++
	}

	for {
		start := -1
		for index, value := range s.buf {
			if value == 0xD3 {
				start = index
				break
			}
		}
		if start < 0 {
			s.buf = s.buf[:0]
			return
		}
		if start > 0 {
			s.buf = s.buf[start:]
		}
		if len(s.buf) < 3 {
			return
		}
		length := int(s.buf[1]&0x03)<<8 | int(s.buf[2])
		if length == 0 || length > 1023 {
			s.length++
			s.parse++
			s.evalParse++
			s.buf = s.buf[1:]
			continue
		}
		total := 3 + length + 3
		if len(s.buf) < total {
			return
		}
		if crc24q(s.buf[:3+length]) != uint32(s.buf[3+length])<<16|uint32(s.buf[3+length+1])<<8|uint32(s.buf[3+length+2]) {
			s.crc++
			s.evalCRC++
			s.buf = s.buf[1:]
			continue
		}

		frameBytes := uint64(total)
		s.frames++
		s.evalFrames++
		info, err := decodeMessage(s.buf[3 : 3+length])
		if err != nil {
			s.parse++
			s.evalParse++
		} else {
			s.applyMessageAt(info, frameBytes, now, detail)
		}
		s.buf = s.buf[total:]
	}
}

func (s *targetState) applyMessage(info messageInfo, frameBytes uint64) {
	// Không throttle ở đường gọi trực tiếp (test/benchmark); ingest truyền
	// DetailInterval qua applyMessageAt.
	s.applyMessageAt(info, frameBytes, time.Now().UTC(), 0)
}

func (s *targetState) applyMessageAt(info messageInfo, frameBytes uint64, now time.Time, detailEvery time.Duration) {
	s.messageTypes[info.Number]++
	s.dirtyTypes[info.Number]++
	s.dirtyBytes[info.Number] += frameBytes
	if info.Unknown {
		s.unknown++
	}
	if info.Ephemeris != nil {
		s.ephemerides[info.Ephemeris.key()] = info.Ephemeris
	}
	if info.MSM {
		s.msm++
		system := info.Number / 10
		s.satMasks[system] = info.SatelliteMask
		s.sigMasks[system] = info.SignalMask
		s.cellMasks[system] = info.CellMask
		s.satellites = 0
		s.signals = 0
		s.cells = 0
		for _, mask := range s.satMasks {
			s.satellites += bits.OnesCount64(mask)
		}
		for _, mask := range s.sigMasks {
			s.signals += bits.OnesCount32(mask)
		}
		for _, mask := range s.cellMasks {
			s.cells += bits.OnesCount64(mask)
		}
		s.cnrSum += info.CNRSum
		s.cnrCount += info.CNRCount
		// Phần chi tiết (map tín hiệu + cycle slip + RMS) chỉ cần cho sky plot
		// và thống kê nâng cao; cập nhật tối đa mỗi DetailInterval để giảm cấp
		// phát map/chuỗi cho mỗi epoch MSM (Plan 20, D20-10).
		if detailEvery <= 0 || s.lastObservationAt.IsZero() || now.Sub(s.lastObservationAt) >= detailEvery {
			s.lastObservationAt = now
			s.satSignals[system] = make(map[string]SignalObservation)
			for _, observation := range info.Observations {
				if observation.CNR > 0 {
					key := strconv.Itoa(observation.Satellite) + ":" + strconv.Itoa(observation.Signal)
					s.satSignals[system][key] = SignalObservation{
						System:    systemName(system),
						Satellite: observation.Satellite,
						Signal:    observation.Signal,
						Band:      signalBand(system, observation.Signal),
						Cnr:       observation.CNR,
					}
				}
				if observation.Pseudorange == 0 || observation.Phase == 0 {
					continue
				}
				key := strconv.Itoa(observation.System) + ":" +
					strconv.Itoa(observation.Satellite) + ":" +
					strconv.Itoa(observation.Signal)
				divergence := observation.Phase - observation.Pseudorange
				if previous, ok := s.cellHistory[key]; ok && previous.has {
					delta := divergence - previous.divergence
					if math.Abs(delta) > 0.12 {
						s.cycleSlips++
					}
					if math.Abs(delta) <= 10 {
						s.rmsWindow = append(s.rmsWindow, delta)
						s.rmsWindowSum += delta * delta
						if len(s.rmsWindow) > 300 {
							s.rmsWindowSum -= s.rmsWindow[0] * s.rmsWindow[0]
							s.rmsWindow = s.rmsWindow[1:]
						}
					}
					s.codePhaseSamples = uint64(len(s.rmsWindow))
				}
				s.cellHistory[key] = cellHistory{divergence: divergence, has: true}
				s.observationCount++
			}
		}
	}
	if info.Has1005 {
		s.has1005 = true
	}
	if info.Has1006 {
		s.has1006 = true
	}
	if info.Has1007 {
		s.has1007 = true
	}
	if info.Has1008 {
		s.has1008 = true
	}
	if info.Has1033 {
		s.has1033 = true
	}
	if info.HasStation {
		s.hasStation = true
		s.stationID = info.StationID
		if !s.hasFirstStation {
			s.hasFirstStation = true
			s.firstStationID = info.StationID
		}
	}
	if info.HasARP {
		if s.hasARP {
			dx := float64(info.ARPX) - float64(s.arpX)
			dy := float64(info.ARPY) - float64(s.arpY)
			dz := float64(info.ARPZ) - float64(s.arpZ)
			s.arpDeltaM = boundARPDeltaM(math.Sqrt(dx*dx+dy*dy+dz*dz) / 1000.0)
			s.hasARPDelta = true
		}
		s.hasARP = true
		s.arpX = info.ARPX
		s.arpY = info.ARPY
		s.arpZ = info.ARPZ
	}
	if info.Antenna != "" {
		s.antenna = info.Antenna
	}
}

func boundARPDeltaM(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) || value > maxStoredARPDeltaM {
		return maxStoredARPDeltaM
	}
	if value < 0 {
		return 0
	}
	return value
}

func (s *targetState) averageCNR() float64 {
	if s.cnrCount == 0 {
		return 0
	}
	return s.cnrSum / float64(s.cnrCount)
}

func (s *targetState) constellations() []Constellation {
	names := map[int]string{
		107: "GPS",
		108: "GLONASS",
		109: "Galileo",
		110: "SBAS",
		111: "QZSS",
		112: "BeiDou",
	}
	systems := make([]int, 0, len(s.satMasks))
	for system := range s.satMasks {
		systems = append(systems, system)
	}
	sort.Ints(systems)
	result := make([]Constellation, 0, len(systems))
	for _, system := range systems {
		result = append(result, Constellation{
			System:     names[system],
			Satellites: bits.OnesCount64(s.satMasks[system]),
			Signals:    bits.OnesCount32(s.sigMasks[system]),
			Cells:      bits.OnesCount64(s.cellMasks[system]),
		})
	}
	return result
}

func (s *targetState) baselineMedian() (int, int) {
	if len(s.base) == 0 {
		return 0, 0
	}
	sat := make([]int, 0, len(s.base))
	cells := make([]int, 0, len(s.base))
	for _, observation := range s.base {
		sat = append(sat, observation.satellites)
		cells = append(cells, observation.cells)
	}
	sort.Ints(sat)
	sort.Ints(cells)
	return sat[len(sat)/2], cells[len(cells)/2]
}

// snapshot trả về đầy đủ chi tiết (sky plot + CNR theo tín hiệu) cho API live.
func (s *targetState) snapshot(now time.Time, opts Options) Snapshot {
	return s.snapshotMode(now, opts, true)
}

// summarySnapshot bỏ phần chi tiết nặng (sky plot/signal) để dùng cho tick
// đánh giá 5 s và ghi mẫu (Plan 20, D20-9).
func (s *targetState) summarySnapshot(now time.Time, opts Options) Snapshot {
	return s.snapshotMode(now, opts, false)
}

func (s *targetState) snapshotMode(now time.Time, opts Options, detail bool) Snapshot {
	state := "unknown"
	ageMs := int64(0)
	if !s.lastDataAt.IsZero() {
		ageMs = now.Sub(s.lastDataAt).Milliseconds()
		if ageMs < 0 {
			ageMs = 0
		}
		if s.frames > 0 {
			if ageMs <= opts.StaleAfter.Milliseconds() {
				state = "streaming"
			} else {
				state = "stale"
			}
		}
	}
	baselineSat, baselineCells := s.baselineMedian()
	streaming := state == "streaming"
	satellites := s.satellites
	signals := s.signals
	cells := s.cells
	msmEpochs := s.msm
	avgCnr := s.averageCNR()
	cnrAvailable := s.cnrCount > 0
	if !streaming {
		satellites = 0
		signals = 0
		cells = 0
		msmEpochs = 0
		avgCnr = 0
		cnrAvailable = false
	}
	recentFrames := uint64(0)
	recentCRC := uint64(0)
	recentParse := uint64(0)
	for _, bucket := range s.recent {
		recentFrames += bucket.frames
		recentCRC += bucket.crc
		recentParse += bucket.parse
	}
	if recentFrames == 0 {
		recentFrames = s.frames
		recentCRC = s.crc
		recentParse = s.parse
	}
	score := s.score
	parts := s.scoreParts
	// Điểm cache chỉ dùng khi trạng thái không đổi. Trước đây stale tính điểm 0
	// rồi cache 5 s; khi vừa có dữ liệu lại, snapshot báo streaming + score 0
	// và sinh alert score_zero giả (D20-6).
	if s.hasScore && s.scoreState != state {
		s.hasScore = false
	}
	if !s.hasScore || now.Sub(s.scoreAt) >= opts.ScoreInterval {
		if streaming {
			score, parts = scoreFor(scoreInput{
				State:         state,
				AgeMs:         ageMs,
				Gaps:          s.gaps,
				Frames:        recentFrames,
				CRCErrors:     recentCRC,
				ParseErrors:   recentParse,
				MSMEpochs:     msmEpochs,
				Satellites:    satellites,
				Signals:       signals,
				Cells:         cells,
				BaselineSat:   baselineSat,
				BaselineCells: baselineCells,
				AvgCnr:        avgCnr,
				CNRAvailable:  cnrAvailable,
				MetadataOK:    s.has1005 || s.has1006,
				HasAntenna:    s.antenna != "",
				ARPDeltaM:     s.arpDeltaM,
				HasARPDelta:   s.hasARPDelta,
			})
		} else {
			score = 0
			parts = ScoreParts{}
		}
		s.score = score
		s.scoreParts = parts
		s.scoreAt = now
		s.hasScore = true
		s.scoreState = state
	}
	types := make(map[int]uint64, len(s.messageTypes))
	for key, value := range s.messageTypes {
		types[key] = value
	}
	var constellations []Constellation
	if detail && streaming {
		constellations = s.constellations()
	}
	cycleSlipRate := 0.0
	if s.observationCount > 0 {
		cycleSlipRate = 100 * float64(s.cycleSlips) / float64(s.observationCount)
	}
	codePhaseRms := 0.0
	if s.codePhaseSamples > 0 {
		codePhaseRms = math.Sqrt(s.rmsWindowSum / float64(s.codePhaseSamples))
	}
	var signalsCNR []SignalObservation
	var skyPlot []SkyPlotPoint
	skyPlotReason := "Chưa có dữ liệu trực tiếp"
	if detail {
		cached := s.hasDetail && now.Sub(s.detailAt) < opts.DetailInterval
		switch {
		case !streaming:
			signalsCNR = nil
			skyPlot = nil
			s.detailAt = now
			s.hasDetail = true
			s.detailSignals = nil
			s.detailSky = nil
			s.detailReason = skyPlotReason
		case cached:
			signalsCNR = s.detailSignals
			skyPlot = s.detailSky
			if s.detailReason != "" {
				skyPlotReason = s.detailReason
			}
		default:
			for _, bySatellite := range s.satSignals {
				for _, item := range bySatellite {
					signalsCNR = append(signalsCNR, item)
				}
			}
			sort.Slice(signalsCNR, func(i, j int) bool {
				if signalsCNR[i].System != signalsCNR[j].System {
					return signalsCNR[i].System < signalsCNR[j].System
				}
				if signalsCNR[i].Satellite != signalsCNR[j].Satellite {
					return signalsCNR[i].Satellite < signalsCNR[j].Satellite
				}
				return signalsCNR[i].Signal < signalsCNR[j].Signal
			})
			skyPlot, skyPlotReason = skyPlotFor(
				s.ephemerides,
				signalsCNR,
				s.arpX,
				s.arpY,
				s.arpZ,
				now,
			)
			s.detailAt = now
			s.hasDetail = true
			s.detailSignals = signalsCNR
			s.detailSky = skyPlot
			s.detailReason = skyPlotReason
		}
	}
	snapshot := Snapshot{
		TargetType:       s.target.Type,
		TargetID:         s.target.ID,
		MountpointID:     s.target.MountpointID,
		Direction:        s.target.Direction,
		Ts:               now.Format(time.RFC3339Nano),
		Score:            score,
		ScoreParts:       parts,
		State:            state,
		Frames:           s.frames,
		Bytes:            s.bytes,
		CRCErrors:        s.crc,
		ParseErrors:      s.parse,
		LengthErrors:     s.length,
		UnknownMessages:  s.unknown,
		MSMEpochs:        msmEpochs,
		Satellites:       satellites,
		Signals:          signals,
		Cells:            cells,
		Constellations:   constellations,
		AvgCnr:           avgCnr,
		CNRAvailable:     cnrAvailable,
		Antenna:          s.antenna,
		AgeMs:            ageMs,
		LatencyMs:        ageMs,
		CycleSlips:       s.cycleSlips,
		CycleSlipRate:    cycleSlipRate,
		CodePhaseRmsM:    codePhaseRms,
		CodePhaseSamples: s.codePhaseSamples,
		Observations:     s.observationCount,
		SkyPlotAvailable: len(skyPlot) > 0,
		SkyPlotReason:    skyPlotReason,
		SkyPlot:          skyPlot,
		SignalsCNR:       signalsCNR,
		Gaps:             s.gaps,
		MetadataOK:       s.has1005 || s.has1006,
		BaselineSat:      baselineSat,
		BaselineCells:    baselineCells,
		MessageTypes:     types,
		Live:             state == "streaming",
	}
	if s.hasStation {
		value := s.stationID
		snapshot.ReportedStation = &value
	}
	if s.hasARP {
		x, y, z := s.arpX, s.arpY, s.arpZ
		snapshot.ARPX = &x
		snapshot.ARPY = &y
		snapshot.ARPZ = &z
	}
	if s.hasARPDelta {
		value := s.arpDeltaM
		snapshot.ARPDeltaM = &value
	}
	return snapshot
}

func (a *Analyzer) Snapshot() []Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now().UTC()
	items := make([]Snapshot, 0, len(a.targets))
	byJob := make(map[int64]map[string]Snapshot)
	for _, state := range a.targets {
		snapshot := state.snapshot(now, a.opts)
		items = append(items, snapshot)
		if snapshot.TargetType == TargetRelayJob {
			if byJob[snapshot.TargetID] == nil {
				byJob[snapshot.TargetID] = make(map[string]Snapshot)
			}
			byJob[snapshot.TargetID][snapshot.Direction] = snapshot
		}
	}
	for _, directions := range byJob {
		upstream, hasUp := directions[DirectionUpstream]
		downstream, hasDown := directions[DirectionDownstream]
		if !hasUp || !hasDown {
			continue
		}
		parity := parityFor(upstream, downstream)
		jobScore := upstream.Score
		if downstream.Score < jobScore {
			jobScore = downstream.Score
		}
		for index := range items {
			if items[index].TargetType != TargetRelayJob || items[index].TargetID != upstream.TargetID {
				continue
			}
			parityCopy := parity
			jobScoreCopy := jobScore
			items[index].Parity = &parityCopy
			items[index].JobScore = &jobScoreCopy
		}
	}
	sortSnapshots(items)
	return items
}

func (a *Analyzer) Health() Health {
	a.mu.Lock()
	defer a.mu.Unlock()
	var parseErrors uint64
	for _, state := range a.targets {
		parseErrors += state.parse
	}
	health := Health{
		QueueDepth:  len(a.queue),
		QueueSize:   cap(a.queue),
		Dropped:     a.dropped,
		ParseErrors: parseErrors,
		Targets:     len(a.targets),
		AlertsOpen:  a.openAlerts,
		QueueBytes:  a.queuedBytes.Load(),
		Time:        time.Now().UTC().Format(time.RFC3339),
	}
	if a.storeDrops != nil {
		health.StoreDrops = a.storeDrops.Dropped()
		health.StoreFailures = a.storeDrops.Failures()
	}
	return health
}

func (a *Analyzer) evaluate(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, state := range a.targets {
		state.recent = append(state.recent, rateBucket{
			frames: state.evalFrames,
			crc:    state.evalCRC,
			parse:  state.evalParse,
		})
		state.evalFrames = 0
		state.evalCRC = 0
		state.evalParse = 0
		if len(state.recent) > 60 {
			state.recent = state.recent[len(state.recent)-60:]
		}
		if state.lastDataAt.IsZero() || now.Sub(state.lastDataAt) > a.opts.StaleAfter {
			state.satellites = 0
			state.signals = 0
			state.cells = 0
			state.cnrSum = 0
			state.cnrCount = 0
		}
		if state.satellites > 0 || state.cells > 0 {
			state.base = append(state.base, baselineObs{
				satellites: state.satellites,
				cells:      state.cells,
			})
			if len(state.base) > a.opts.BaselineWindow {
				state.base = state.base[len(state.base)-a.opts.BaselineWindow:]
			}
		}
	}

	snapshots := make(map[string]Snapshot, len(a.targets))
	for key, state := range a.targets {
		snapshots[key] = state.summarySnapshot(now, a.opts)
	}

	for key, state := range a.targets {
		snapshot := snapshots[key]
		a.applyScoreAlerts(state, now, snapshot)
		var frames, crc, parse uint64
		for _, bucket := range state.recent {
			frames += bucket.frames
			crc += bucket.crc
			parse += bucket.parse
		}
		badRate := 0.0
		if frames > 0 {
			badRate = float64(crc+parse) / float64(frames)
		}
		baselineSat, _ := state.baselineMedian()

		a.applyAlert(state, now, "quality.no_data", "station_alert", LevelMajor,
			state.frames > 0 && snapshot.AgeMs > 30_000,
			func() map[string]any { return map[string]any{"ageMs": snapshot.AgeMs} })
		a.applyAlert(state, now, "quality.integrity", "station_alert", LevelMajor,
			frames > 0 && badRate > 0.05,
			func() map[string]any { return map[string]any{"rate": badRate, "frames": frames} })
		a.applyAlert(state, now, "quality.metadata_missing", "station_alert", LevelMinor,
			state.frames > 50 && !state.has1005 && !state.has1006,
			func() map[string]any { return map[string]any{"frames": state.frames} })
		a.applyAlert(state, now, "quality.cnr_low", "station_alert", LevelMinor,
			state.cnrCount > 0 && state.averageCNR() > 0 && state.averageCNR() < 25,
			func() map[string]any { return map[string]any{"avgCnr": state.averageCNR()} })
		a.applyAlert(state, now, "quality.arp_jump", "station_alert", LevelMajor,
			state.hasARPDelta && state.arpDeltaM > 5,
			func() map[string]any { return map[string]any{"deltaM": state.arpDeltaM} })
		a.applyAlert(state, now, "quality.msm_drop", "station_alert", LevelMajor,
			baselineSat > 0 && state.satellites < baselineSat/2,
			func() map[string]any {
				return map[string]any{"satellites": state.satellites, "baseline": baselineSat}
			})
		mismatch := state.hasFirstStation && state.hasStation && state.stationID != state.firstStationID
		if state.target.ExpectedStationID > 0 && state.hasStation && state.stationID != state.target.ExpectedStationID {
			mismatch = true
		}
		a.applyAlert(state, now, "quality.station_id_mismatch", "station_alert", LevelMajor,
			mismatch, func() map[string]any {
				return map[string]any{
					"stationId": state.stationID,
					"expected":  state.target.ExpectedStationID,
					"first":     state.firstStationID,
				}
			})
	}

	for key, state := range a.targets {
		if state.target.Type != TargetRelayJob || state.target.Direction != DirectionDownstream {
			continue
		}
		upKey := Target{
			Type:         TargetRelayJob,
			ID:           state.target.ID,
			MountpointID: state.target.MountpointID,
			Direction:    DirectionUpstream,
		}.Key()
		upstreamState := a.targets[upKey]
		if upstreamState == nil {
			continue
		}
		upstream := snapshots[upKey]
		downstream := snapshots[key]
		parity := parityFor(upstream, downstream)
		loss := upstream.Frames > 50 && (downstream.Frames*100 < upstream.Frames*70 || parity < 70)
		a.applyAlert(state, now, "quality.relay_loss", "station_alert", LevelMajor,
			loss, func() map[string]any {
				return map[string]any{"parity": parity, "upstreamFrames": upstream.Frames, "downstreamFrames": downstream.Frames}
			})
	}
}

func (a *Analyzer) applyScoreAlerts(state *targetState, now time.Time, snapshot Snapshot) {
	desired := ""
	code := ""
	level := ""
	if snapshot.State == "streaming" {
		if snapshot.Score == 0 {
			desired = "error"
			code = "quality.score_zero"
			level = LevelCritical
		} else if snapshot.Score < 30 {
			desired = "warning"
			code = "quality.score_low"
			level = LevelMajor
		}
	}
	if desired == state.scoreAlert {
		return
	}
	previous := state.scoreAlert
	state.scoreAlert = desired
	if previous != "" {
		previousCode := "quality.score_low"
		if previous == "error" {
			previousCode = "quality.score_zero"
		}
		if a.store != nil {
			a.store.ResolveAlert(context.Background(), state.target, previousCode, now)
		}
	}
	if desired == "" {
		if previous != "" {
			log.Printf("[quality] score recovered target=%s:%d score=%d",
				state.target.Type, state.target.ID, snapshot.Score)
		}
		return
	}
	if a.store != nil {
		a.store.UpsertAlert(context.Background(), AlertRecord{
			Target:    state.target,
			EventType: "station_alert",
			Code:      code,
			Level:     level,
			FirstSeen: now,
			LastSeen:  now,
			Details: map[string]any{
				"score": snapshot.Score,
				"state": snapshot.State,
			},
		})
	}
	log.Printf("[quality] score %s target=%s:%d score=%d",
		desired, state.target.Type, state.target.ID, snapshot.Score)
}
func lazyDetails(load func() map[string]any) map[string]any {
	if load == nil {
		return nil
	}
	return load()
}

func (a *Analyzer) applyAlert(state *targetState, now time.Time, code, eventType, level string, condition bool, details func() map[string]any) {
	alert := state.alerts[code]
	if alert == nil {
		alert = &alertState{}
		state.alerts[code] = alert
	}
	if condition {
		alert.okCount = 0
		if alert.open {
			if now.Sub(alert.lastEmit) >= 10*time.Second && a.store != nil {
				alert.lastEmit = now
				a.store.UpsertAlert(context.Background(), AlertRecord{
					Target:    state.target,
					EventType: eventType,
					Code:      code,
					Level:     level,
					FirstSeen: now,
					LastSeen:  now,
					Details:   lazyDetails(details),
				})
			}
			return
		}
		alert.count++
		if alert.count >= a.opts.AlertWindows {
			alert.open = true
			alert.lastEmit = now
			a.openAlerts++
			if a.store != nil {
				a.store.UpsertAlert(context.Background(), AlertRecord{
					Target:    state.target,
					EventType: eventType,
					Code:      code,
					Level:     level,
					FirstSeen: now,
					LastSeen:  now,
					Details:   lazyDetails(details),
				})
			}
		}
		return
	}

	alert.count = 0
	if !alert.open {
		alert.okCount = 0
		return
	}
	alert.okCount++
	if alert.okCount >= a.opts.ResolveWindows {
		alert.open = false
		alert.okCount = 0
		if a.openAlerts > 0 {
			a.openAlerts--
		}
		if a.store != nil {
			a.store.ResolveAlert(context.Background(), state.target, code, now)
		}
	}
}

func (a *Analyzer) flushStats(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.store == nil {
		return
	}
	hourStart := now.UTC().Truncate(time.Hour)
	rows := make([]MessageStat, 0)
	for _, state := range a.targets {
		for messageType, count := range state.dirtyTypes {
			if count == 0 {
				continue
			}
			rows = append(rows, MessageStat{
				Target:       state.target,
				HourStartUTC: hourStart,
				MessageType:  messageType,
				Count:        count,
				Bytes:        state.dirtyBytes[messageType],
				LastSeenAt:   now,
			})
		}
		state.dirtyTypes = make(map[int]uint64)
		state.dirtyBytes = make(map[int]uint64)
	}
	if len(rows) > 0 {
		a.store.SaveMessageStats(context.Background(), rows)
	}
}

func (a *Analyzer) emitSamples(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.store == nil {
		return
	}
	rows := make([]Sample, 0, len(a.targets))
	for _, state := range a.targets {
		snapshot := state.snapshot(now, a.opts)
		delta := Sample{
			Target:       state.target,
			Ts:           now,
			WindowSec:    a.opts.SampleWindowSec,
			Score:        snapshot.Score,
			State:        snapshot.State,
			Frames:       state.frames - state.mark.frames,
			Bytes:        state.bytes - state.mark.bytes,
			CRCErrors:    state.crc - state.mark.crc,
			ParseErrors:  state.parse - state.mark.parse,
			Unknown:      state.unknown - state.mark.unknown,
			MSMEpochs:    state.msm - state.mark.msm,
			Satellites:   snapshot.Satellites,
			Signals:      snapshot.Signals,
			Cells:        snapshot.Cells,
			AvgCnr:       snapshot.AvgCnr,
			StationID:    snapshot.ReportedStation,
			ARPX:         snapshot.ARPX,
			ARPY:         snapshot.ARPY,
			ARPZ:         snapshot.ARPZ,
			ARPDeltaM:    snapshot.ARPDeltaM,
			Antenna:      snapshot.Antenna,
			AgeMs:        snapshot.AgeMs,
			Gaps:         state.gaps - state.mark.gaps,
			CNRAvailable: snapshot.CNRAvailable,
			Details: map[string]any{
				"scoreParts":        snapshot.ScoreParts,
				"metadataOk":        snapshot.MetadataOK,
				"baselineSat":       snapshot.BaselineSat,
				"baselineCells":     snapshot.BaselineCells,
				"lengthErrors":      snapshot.LengthErrors,
				"unknownMessages":   snapshot.UnknownMessages,
				"reportedStationId": snapshot.ReportedStation,
				"constellations":    snapshot.Constellations,
				"latencyMs":         snapshot.LatencyMs,
				"cycleSlips":        snapshot.CycleSlips,
				"cycleSlipRate":     snapshot.CycleSlipRate,
				"codePhaseRmsM":     snapshot.CodePhaseRmsM,
				"codePhaseSamples":  snapshot.CodePhaseSamples,
				"observations":      snapshot.Observations,
				"skyPlotAvailable":  snapshot.SkyPlotAvailable,
				"skyPlotReason":     snapshot.SkyPlotReason,
			},
		}
		state.mark = sampleMark{
			frames:  state.frames,
			bytes:   state.bytes,
			crc:     state.crc,
			parse:   state.parse,
			unknown: state.unknown,
			msm:     state.msm,
			gaps:    state.gaps,
		}
		rows = append(rows, delta)
	}
	if len(rows) > 0 {
		a.store.SaveSamples(context.Background(), rows)
	}
}

func sqrt(value float64) float64 {
	if value <= 0 {
		return 0
	}
	guess := value
	for i := 0; i < 20; i++ {
		guess = 0.5 * (guess + value/guess)
	}
	return guess
}

// crc24q mirrors the CRC used by RTCM3 framing. It deliberately lives here so
// the analyzer can validate frames without mutating or re-serializing bytes.
func crc24q(data []byte) uint32 {
	crc := uint32(0)
	for _, b := range data {
		crc ^= uint32(b) << 16
		for i := 0; i < 8; i++ {
			crc <<= 1
			if crc&0x1000000 != 0 {
				crc ^= 0x1864CFB
			}
		}
	}
	return crc & 0xFFFFFF
}
