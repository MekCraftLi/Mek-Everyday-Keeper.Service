package energy

const thermostatModelVersion = "thermal-rc-ols-v1.1"

type AcModelReport struct {
	Meta               AcModelMeta           `json:"meta"`
	Policy             ThermostatPolicy      `json:"policy"`
	LiveState          AcLiveDebugState      `json:"live_state"`
	Decision           AcAutoDecision        `json:"decision"`
	ThermalModel       AcThermalModel        `json:"thermal_model"`
	ActivityProfile    AcActivityProfile     `json:"activity_profile"`
	SetpointMatrix     []SetpointOption      `json:"setpoint_matrix"`
	RuntimeScenarios   []RuntimeScenario     `json:"runtime_scenarios"`
	Diagnostics        AcModelDiagnostics    `json:"diagnostics"`
	DataCollectionPlan []DataCollectionItem  `json:"data_collection_plan"`
	Weather            *WeatherDiagnostics   `json:"weather,omitempty"`
	InternalHeat       *InternalHeatStats    `json:"internal_heat,omitempty"`
	Defrost            *DefrostStats         `json:"defrost,omitempty"`
	Feedback           *ThermalFeedbackStats `json:"feedback,omitempty"`
}

type WeatherDiagnostics struct {
	SampledAt           string   `json:"sampled_at,omitempty"`
	StationName         string   `json:"station_name,omitempty"`
	Source              string   `json:"source,omitempty"`
	TotalWeatherSamples int      `json:"total_weather_samples"`
	PairedOffsetSamples int      `json:"paired_offset_samples"`
	AcSensorVsNmcBiasC  *float64 `json:"ac_sensor_vs_nmc_bias_c,omitempty"`
	OutdoorTempC        *float64 `json:"outdoor_temp_c,omitempty"`
	FeelsTempC          *float64 `json:"feels_temp_c,omitempty"`
	HumidityPct         *float64 `json:"humidity_pct,omitempty"`
	WindSpeedMs         *float64 `json:"wind_speed_ms,omitempty"`
	WindDir             string   `json:"wind_dir,omitempty"`
	WindPower           string   `json:"wind_power,omitempty"`
	PressureHpa         *float64 `json:"pressure_hpa,omitempty"`
	WeatherInfo         string   `json:"weather_info,omitempty"`
	Sunrise             string   `json:"sunrise,omitempty"`
	Sunset              string   `json:"sunset,omitempty"`
	ForecastNextMinC    *float64 `json:"forecast_next_min_c,omitempty"`
	ForecastNextMaxC    *float64 `json:"forecast_next_max_c,omitempty"`
	ForecastNextInfo    string   `json:"forecast_next_info,omitempty"`
}

type InternalHeatStats struct {
	PairedIntervals int     `json:"paired_intervals"`
	AvgTotalMeterW  float64 `json:"avg_total_meter_w"`
	AvgAcPowerW     float64 `json:"avg_ac_power_w"`
	MedianInternalW float64 `json:"median_internal_w"`
	MeanInternalW   float64 `json:"mean_internal_w"`
	P90InternalW    float64 `json:"p90_internal_w"`
	Note            string  `json:"note"`
}

type DefrostEvent struct {
	StartAt      string  `json:"start_at"`
	DurationMin  float64 `json:"duration_min"`
	MinPowerW    float64 `json:"min_power_w"`
	PeakReboundW float64 `json:"peak_rebound_w"`
}

type DefrostStats struct {
	EventCount      int            `json:"event_count"`
	AvgDurationMin  float64        `json:"avg_duration_min"`
	AvgPeakReboundW float64        `json:"avg_peak_rebound_w"`
	RecentEvents    []DefrostEvent `json:"recent_events"`
}

type ThermalFeedbackStats struct {
	TotalCount        int                     `json:"total_count"`
	ColdCount         int                     `json:"cold_count"`
	ComfortCount      int                     `json:"comfort_count"`
	WarmCount         int                     `json:"warm_count"`
	VentCount         int                     `json:"vent_count"`
	ActiveVentilation bool                    `json:"active_ventilation"`
	Recent            []ThermalFeedbackRecord `json:"recent"`
}

type AcModelMeta struct {
	ModelVersion       string  `json:"model_version"`
	ComputedAt         string  `json:"computed_at"`
	ComputedTS         int64   `json:"computed_ts"`
	LookbackDays       int     `json:"lookback_days"`
	AcSamplesTotal     int     `json:"ac_samples_total"`
	HeatingSamples     int     `json:"heating_samples"`
	CoolingSamples     int     `json:"cooling_samples"`
	SteadySamples      int     `json:"steady_samples"`
	DataSpanDays       float64 `json:"data_span_days"`
	UnitPriceRmbPerKwh float64 `json:"unit_price_rmb_per_kwh"`
	IsFlatTariff       bool    `json:"is_flat_tariff"`
	HourlyPriceMin     float64 `json:"hourly_price_min"`
	HourlyPriceMax     float64 `json:"hourly_price_max"`
}

type AcLiveDebugState struct {
	SampledAt            string   `json:"sampled_at"`
	SampleAgeSec         int64    `json:"sample_age_sec"`
	PowerOn              bool     `json:"power_on"`
	Mode                 int64    `json:"mode"`
	ModeName             string   `json:"mode_name"`
	TargetTemp           *float64 `json:"target_temp"`
	IndoorTemp           *float64 `json:"indoor_temp"`
	OutdoorTemp          *float64 `json:"outdoor_temp"`
	OutdoorSource        string   `json:"outdoor_source"`
	DeltaT               *float64 `json:"delta_t"`
	ActualPowerW         *float64 `json:"actual_power_w"`
	PredictedSteadyW     *float64 `json:"predicted_steady_w"`
	PowerResidualW       *float64 `json:"power_residual_w"`
	FanSpeed             *int64   `json:"fan_speed"`
	AuxHeating           bool     `json:"aux_heating"`
	EcoMode              bool     `json:"eco_mode"`
	OperatingRegime      string   `json:"operating_regime"`
	OperatingRegimeLabel string   `json:"operating_regime_label"`
	CurrentRunHours      float64  `json:"current_run_hours"`
	CurrentRunStartAt    string   `json:"current_run_start_at,omitempty"`
	CurrentRunKwh        float64  `json:"current_run_kwh"`
	MinutesSinceLastOff  *float64 `json:"minutes_since_last_off"`
	LastHeatRunHours     *float64 `json:"last_heat_run_hours"`
	SensorPostOffSpike   bool     `json:"sensor_post_off_spike"`
	SensorSpikeNote      string   `json:"sensor_spike_note,omitempty"`
	PcActiveNow          bool     `json:"pc_active_now"`
	PcContinuousMin      float64  `json:"pc_continuous_min"`
	PcTodayActiveHours   float64  `json:"pc_today_active_hours"`
	PcLastActiveAt       string   `json:"pc_last_active_at,omitempty"`
	PcLastProcess        string   `json:"pc_last_process,omitempty"`
	ThermalChargePct     float64  `json:"thermal_charge_pct"`
	ActiveVentilation    bool     `json:"active_ventilation,omitempty"`
	LatestComfortKind    string   `json:"latest_comfort_kind,omitempty"`
}

type RuleTraceItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"` // pass | warn | block | info
	Passed    bool   `json:"passed"`
	Actual    string `json:"actual"`
	Threshold string `json:"threshold"`
	Detail    string `json:"detail"`
}

type AcAutoDecision struct {
	Mode                   string          `json:"mode"`
	Action                 string          `json:"action"` // TURN_ON_HEAT | KEEP_HEATING | LOWER_SETPOINT | COAST_TURN_OFF | STAY_OFF | HOLD_MANUAL
	ActionLabel            string          `json:"action_label"`
	Severity               string          `json:"severity"` // ok | info | warn | action
	RecommendedTargetTemp  *float64        `json:"recommended_target_temp"`
	RecommendedDailyHours  float64         `json:"recommended_daily_hours"`
	RecommendedWindowLabel string          `json:"recommended_window_label"`
	CoastCutoffLabel       string          `json:"coast_cutoff_label"`
	ReasonSummary          string          `json:"reason_summary"`
	RuleTrace              []RuleTraceItem `json:"rule_trace"`
}

type DtBucketStat struct {
	DtCenter     float64 `json:"dt_center"`
	AvgDt        float64 `json:"avg_dt"`
	AvgTout      float64 `json:"avg_tout"`
	Count        int     `json:"count"`
	MeanPowerW   float64 `json:"mean_power_w"`
	MedianPowerW float64 `json:"median_power_w"`
	PredictedW   float64 `json:"predicted_w"`
	ResidualW    float64 `json:"residual_w"`
	RmbPerHour   float64 `json:"rmb_per_hour"`
}

type HeatingOLSModel struct {
	Ready                  bool           `json:"ready"`
	Equation               string         `json:"equation"`
	InterceptW             float64        `json:"intercept_w"`
	SlopeWPerC             float64        `json:"slope_w_per_c"`
	RSquared               float64        `json:"r_squared"`
	RMSEW                  float64        `json:"rmse_w"`
	MAEW                   float64        `json:"mae_w"`
	SampleCount            int            `json:"sample_count"`
	MarginalRmbPerCHr      float64        `json:"marginal_rmb_per_c_hour"`
	LowLoadThresholdDt     float64        `json:"low_load_threshold_dt"`
	MinInverterFloorW      float64        `json:"min_inverter_floor_w"`
	QuadEquation           string         `json:"quad_equation,omitempty"`
	QuadInterceptW         float64        `json:"quad_intercept_w,omitempty"`
	QuadSlopeWPerC         float64        `json:"quad_slope_w_per_c,omitempty"`
	QuadCurveWPerC2        float64        `json:"quad_curve_w_per_c2,omitempty"`
	QuadRSquared           float64        `json:"quad_r_squared,omitempty"`
	QuadRMSEW              float64        `json:"quad_rmse_w,omitempty"`
	ExcludedWarmupSamples  int            `json:"excluded_warmup_samples,omitempty"`
	ExcludedDefrostSamples int            `json:"excluded_defrost_samples,omitempty"`
	DtBuckets              []DtBucketStat `json:"dt_buckets"`
}

type DecaySegment struct {
	StartAt   string  `json:"start_at"`
	DurationH float64 `json:"duration_h"`
	TinStart  float64 `json:"tin_start"`
	TinEnd    float64 `json:"tin_end"`
	AvgTout   float64 `json:"avg_tout"`
	TauH      float64 `json:"tau_h"`
}

type CoastEpisode struct {
	OffAt     string   `json:"off_at"`
	HeatRunH  float64  `json:"heat_run_h"`
	TinOff    float64  `json:"tin_off"`
	ToutOff   float64  `json:"tout_off"`
	Spike15mC *float64 `json:"spike_15m_c"`
	Drop120mC *float64 `json:"drop_120m_c"`
	Drop180mC *float64 `json:"drop_180m_c"`
	Tin180mC  *float64 `json:"tin_180m_c"`
}

type RCDecayModel struct {
	Ready               bool           `json:"ready"`
	TauMedianHours      float64        `json:"tau_median_hours"`
	TauMeanHours        float64        `json:"tau_mean_hours"`
	SegmentCount        int            `json:"segment_count"`
	ShortHeatDrop2hC    *float64       `json:"short_heat_drop_2h_c"`
	LongHeatDrop2hC     *float64       `json:"long_heat_drop_2h_c"`
	LongHeatDrop3hC     *float64       `json:"long_heat_drop_3h_c"`
	AvgPostOffSpike15mC *float64       `json:"avg_post_off_spike_15m_c"`
	Segments            []DecaySegment `json:"segments"`
	CoastEpisodes       []CoastEpisode `json:"coast_episodes"`
}

type ColdStartEpisode struct {
	StartAt     string  `json:"start_at"`
	DurationH   float64 `json:"duration_h"`
	TinStart    float64 `json:"tin_start"`
	TargetTemp  float64 `json:"target_temp"`
	Tout        float64 `json:"tout"`
	AvgPower30m float64 `json:"avg_power_30m_w"`
	AvgSteadyW  float64 `json:"avg_steady_w"`
	OverheadKwh float64 `json:"overhead_kwh"`
	Rise15mC    float64 `json:"rise_15m_c"`
}

type ColdStartModel struct {
	EpisodeCount    int                `json:"episode_count"`
	AvgPower30mW    float64            `json:"avg_power_30m_w"`
	AvgSteadyW      float64            `json:"avg_steady_w"`
	AvgOverheadKwh  float64            `json:"avg_overhead_kwh"`
	AvgOverheadRmb  float64            `json:"avg_overhead_rmb"`
	Avg15mTempRiseC float64            `json:"avg_15m_temp_rise_c"`
	Episodes        []ColdStartEpisode `json:"episodes"`
}

type AcThermalModel struct {
	HeatingOLS HeatingOLSModel `json:"heating_ols"`
	RCDecay    RCDecayModel    `json:"rc_decay"`
	ColdStart  ColdStartModel  `json:"cold_start"`
	RefToutC   float64         `json:"ref_tout_c"`
	RefToutSrc string          `json:"ref_tout_src"`
}

type HourlyActivityPoint struct {
	Hour            int      `json:"hour"`
	PcActiveMinDay  float64  `json:"pc_active_min_day"`
	PcSwitchesTotal int      `json:"pc_switches_total"`
	AcOnPct         float64  `json:"ac_on_pct"`
	AvgOutdoorTempC *float64 `json:"avg_outdoor_temp_c"`
}

type AcActivityProfile struct {
	WakingDaysAnalyzed   int                   `json:"waking_days_analyzed"`
	MedianDailyWorkHours float64               `json:"median_daily_work_hours"`
	MeanDailyWorkHours   float64               `json:"mean_daily_work_hours"`
	PeakWindowLabel      string                `json:"peak_window_label"`
	Hourly               []HourlyActivityPoint `json:"hourly"`
}

type SetpointOption struct {
	TargetTempC        float64 `json:"target_temp_c"`
	DeltaT             float64 `json:"delta_t"`
	PredictedSteadyW   float64 `json:"predicted_steady_w"`
	RmbPerHour         float64 `json:"rmb_per_hour"`
	DailyKwhOptimal    float64 `json:"daily_kwh_optimal"`
	DailyRmbOptimal    float64 `json:"daily_rmb_optimal"`
	MonthlyRmbOptimal  float64 `json:"monthly_rmb_optimal"`
	DailyRmbFullWork   float64 `json:"daily_rmb_full_work"`
	DeltaVsEcoMonthRmb float64 `json:"delta_vs_eco_month_rmb"`
	CopRegime          string  `json:"cop_regime"`
	Recommended        bool    `json:"recommended"`
}

type RuntimeScenario struct {
	Label       string  `json:"label"`
	Hours       float64 `json:"hours"`
	CoastHours  float64 `json:"coast_hours"`
	DailyKwh    float64 `json:"daily_kwh"`
	DailyRmb    float64 `json:"daily_rmb"`
	MonthlyRmb  float64 `json:"monthly_rmb"`
	Recommended bool    `json:"recommended"`
	Note        string  `json:"note"`
}

type TargetCoverage struct {
	TargetTempC float64 `json:"target_temp_c"`
	Samples     int     `json:"samples"`
	AvgTout     float64 `json:"avg_tout"`
	AvgPowerW   float64 `json:"avg_power_w"`
}

type AcModelDiagnostics struct {
	ConfidenceScore       int              `json:"confidence_score"`
	ConfidenceLevel       string           `json:"confidence_level"`
	MissingRawSensors     []string         `json:"missing_raw_sensors"`
	TargetTempCoverage    []TargetCoverage `json:"target_temp_coverage"`
	KnownBiases           []string         `json:"known_biases"`
	NextCalibrationTarget string           `json:"next_calibration_target"`
}

type DataCollectionItem struct {
	Priority      string `json:"priority"` // P0 | P1 | P2
	Title         string `json:"title"`
	CurrentStatus string `json:"current_status"`
	WhyNeeded     string `json:"why_needed"`
	HowToCollect  string `json:"how_to_collect"`
	ModelUpgrade  string `json:"model_upgrade"`
}

type acRowLite struct {
	TS       int64
	PowerOn  int
	Mode     int64
	ModeName string
	TSet     *float64
	TIn      *float64
	TOut     *float64
	Fan      *int64
	Eco      int
	Aux      int
	PowerW   *float64
	TotalKwh *float64
}

