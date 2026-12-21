// Package crops suggests irrigation settings from what is planted, its
// growth phase and the soil. Most growers don't know which moisture target
// to use; picking "tomato, flowering, clay soil" is something they can do.
//
// The numbers are starting points on the Ground Guard probe's 0–100% scale
// (calibrated dry → wet), not agronomic volumetric water content. They are
// meant to be adjusted after watching a zone for a few days.
package crops

import "math"

type Phase struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Notes string `json:"notes,omitempty"`
	// Target moisture: irrigate below this.
	MoistureThreshold int32 `json:"moisture_threshold"`
	// How long the soil must stay below the target before watering.
	DryTimeMinutes int32 `json:"dry_time_minutes"`
	// One run, on medium soil.
	IrrigationDurationSeconds int32 `json:"irrigation_duration_seconds"`
	MaxIrrigationsPerDay      int32 `json:"max_irrigations_per_day"`
}

type Crop struct {
	Key    string  `json:"key"`
	Name   string  `json:"name"`
	Phases []Phase `json:"phases"`
}

// Soil changes how water is held: sand drains fast (shorter, more frequent
// runs, slightly higher target), clay holds water (longer, fewer runs).
type Soil struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// Added to the phase's target.
	ThresholdOffset int32 `json:"threshold_offset"`
	// Multiplies the run length.
	DurationFactor float64 `json:"duration_factor"`
	// Multiplies the wait time.
	DryTimeFactor float64 `json:"dry_time_factor"`
	// Added to the maximum runs per day.
	ExtraRunsPerDay int32 `json:"extra_runs_per_day"`
}

var catalog = []Crop{
	{Key: "alface", Name: "Alface e folhosas", Phases: []Phase{
		{Key: "muda", Name: "Muda / pegamento", MoistureThreshold: 60, DryTimeMinutes: 15, IrrigationDurationSeconds: 300, MaxIrrigationsPerDay: 6, Notes: "Raiz rasa: solo sempre úmido, regas curtas."},
		{Key: "crescimento", Name: "Crescimento", MoistureThreshold: 55, DryTimeMinutes: 20, IrrigationDurationSeconds: 480, MaxIrrigationsPerDay: 4},
		{Key: "colheita", Name: "Perto da colheita", MoistureThreshold: 50, DryTimeMinutes: 30, IrrigationDurationSeconds: 480, MaxIrrigationsPerDay: 3},
	}},
	{Key: "tomate", Name: "Tomate", Phases: []Phase{
		{Key: "muda", Name: "Muda / pegamento", MoistureThreshold: 55, DryTimeMinutes: 20, IrrigationDurationSeconds: 300, MaxIrrigationsPerDay: 4},
		{Key: "crescimento", Name: "Crescimento", MoistureThreshold: 50, DryTimeMinutes: 30, IrrigationDurationSeconds: 600, MaxIrrigationsPerDay: 3},
		{Key: "floracao", Name: "Floração e frutificação", MoistureThreshold: 55, DryTimeMinutes: 30, IrrigationDurationSeconds: 900, MaxIrrigationsPerDay: 3, Notes: "Fase mais sensível: falta de água causa queda de flores e fundo-preto."},
		{Key: "maturacao", Name: "Maturação", MoistureThreshold: 40, DryTimeMinutes: 60, IrrigationDurationSeconds: 600, MaxIrrigationsPerDay: 2, Notes: "Menos água concentra o sabor e evita rachaduras."},
	}},
	{Key: "pimentao", Name: "Pimentão e pimenta", Phases: []Phase{
		{Key: "crescimento", Name: "Crescimento", MoistureThreshold: 50, DryTimeMinutes: 30, IrrigationDurationSeconds: 600, MaxIrrigationsPerDay: 3},
		{Key: "producao", Name: "Floração e produção", MoistureThreshold: 55, DryTimeMinutes: 30, IrrigationDurationSeconds: 900, MaxIrrigationsPerDay: 3},
	}},
	{Key: "morango", Name: "Morango", Phases: []Phase{
		{Key: "crescimento", Name: "Crescimento", MoistureThreshold: 55, DryTimeMinutes: 20, IrrigationDurationSeconds: 300, MaxIrrigationsPerDay: 4},
		{Key: "producao", Name: "Produção", MoistureThreshold: 55, DryTimeMinutes: 20, IrrigationDurationSeconds: 420, MaxIrrigationsPerDay: 4, Notes: "Regas curtas e frequentes; evite encharcar para não apodrecer os frutos."},
	}},
	{Key: "feijao", Name: "Feijão", Phases: []Phase{
		{Key: "vegetativo", Name: "Vegetativo", MoistureThreshold: 45, DryTimeMinutes: 60, IrrigationDurationSeconds: 900, MaxIrrigationsPerDay: 2},
		{Key: "floracao", Name: "Floração e enchimento", MoistureThreshold: 55, DryTimeMinutes: 45, IrrigationDurationSeconds: 1200, MaxIrrigationsPerDay: 2},
	}},
	{Key: "milho", Name: "Milho", Phases: []Phase{
		{Key: "vegetativo", Name: "Vegetativo", MoistureThreshold: 45, DryTimeMinutes: 60, IrrigationDurationSeconds: 1200, MaxIrrigationsPerDay: 2},
		{Key: "pendoamento", Name: "Pendoamento e espigamento", MoistureThreshold: 55, DryTimeMinutes: 45, IrrigationDurationSeconds: 1500, MaxIrrigationsPerDay: 2, Notes: "Falta de água nesta fase derruba a produção."},
	}},
	{Key: "cafe", Name: "Café", Phases: []Phase{
		{Key: "formacao", Name: "Formação (até 2 anos)", MoistureThreshold: 45, DryTimeMinutes: 120, IrrigationDurationSeconds: 1800, MaxIrrigationsPerDay: 1},
		{Key: "producao", Name: "Produção", MoistureThreshold: 40, DryTimeMinutes: 180, IrrigationDurationSeconds: 2400, MaxIrrigationsPerDay: 1},
		{Key: "estresse", Name: "Estresse para florada", MoistureThreshold: 25, DryTimeMinutes: 720, IrrigationDurationSeconds: 2400, MaxIrrigationsPerDay: 1, Notes: "Seca controlada para uniformizar a florada; volte para Produção depois."},
	}},
	{Key: "citros", Name: "Citros", Phases: []Phase{
		{Key: "formacao", Name: "Formação", MoistureThreshold: 45, DryTimeMinutes: 120, IrrigationDurationSeconds: 1800, MaxIrrigationsPerDay: 1},
		{Key: "producao", Name: "Produção", MoistureThreshold: 40, DryTimeMinutes: 180, IrrigationDurationSeconds: 2700, MaxIrrigationsPerDay: 1},
	}},
	{Key: "gramado", Name: "Gramado", Phases: []Phase{
		{Key: "implantacao", Name: "Implantação (primeiras semanas)", MoistureThreshold: 50, DryTimeMinutes: 30, IrrigationDurationSeconds: 300, MaxIrrigationsPerDay: 3},
		{Key: "manutencao", Name: "Manutenção", MoistureThreshold: 35, DryTimeMinutes: 240, IrrigationDurationSeconds: 1200, MaxIrrigationsPerDay: 1, Notes: "Regas longas e espaçadas aprofundam a raiz."},
	}},
	{Key: "ervas", Name: "Ervas e temperos", Phases: []Phase{
		{Key: "geral", Name: "Geral", MoistureThreshold: 45, DryTimeMinutes: 60, IrrigationDurationSeconds: 300, MaxIrrigationsPerDay: 2},
	}},
	{Key: "flores", Name: "Flores e jardim", Phases: []Phase{
		{Key: "geral", Name: "Geral", MoistureThreshold: 45, DryTimeMinutes: 60, IrrigationDurationSeconds: 480, MaxIrrigationsPerDay: 2},
	}},
}

var soils = []Soil{
	{Key: "arenoso", Name: "Arenoso (solto, seca rápido)", ThresholdOffset: 5, DurationFactor: 0.6, DryTimeFactor: 0.5, ExtraRunsPerDay: 2},
	{Key: "medio", Name: "Médio (terra de horta)", ThresholdOffset: 0, DurationFactor: 1, DryTimeFactor: 1, ExtraRunsPerDay: 0},
	{Key: "argiloso", Name: "Argiloso (barro, segura água)", ThresholdOffset: -5, DurationFactor: 1.4, DryTimeFactor: 1.5, ExtraRunsPerDay: -1},
}

// Catalog returns every crop with its phases.
func Catalog() []Crop { return catalog }

// Soils returns the soil types.
func Soils() []Soil { return soils }

// Suggestion is the settings for one crop, phase and soil.
type Suggestion struct {
	Crop                      string `json:"crop"`
	Phase                     string `json:"phase"`
	Soil                      string `json:"soil"`
	MoistureThreshold         int32  `json:"moisture_threshold"`
	DryTimeMinutes            int32  `json:"dry_time_minutes"`
	IrrigationDurationSeconds int32  `json:"irrigation_duration_seconds"`
	MaxIrrigationsPerDay      int32  `json:"max_irrigations_per_day"`
	Notes                     string `json:"notes,omitempty"`
}

// Suggest returns the settings for crop/phase/soil, or false when any of
// them is unknown.
func Suggest(cropKey, phaseKey, soilKey string) (Suggestion, bool) {
	phase, ok := findPhase(cropKey, phaseKey)
	if !ok {
		return Suggestion{}, false
	}
	soil, ok := findSoil(soilKey)
	if !ok {
		return Suggestion{}, false
	}
	return Suggestion{
		Crop:                      cropKey,
		Phase:                     phaseKey,
		Soil:                      soilKey,
		MoistureThreshold:         clamp(phase.MoistureThreshold+soil.ThresholdOffset, 10, 90),
		DryTimeMinutes:            clamp(scale(phase.DryTimeMinutes, soil.DryTimeFactor), 1, 10080),
		IrrigationDurationSeconds: clamp(roundToMinute(scale(phase.IrrigationDurationSeconds, soil.DurationFactor)), 60, 21600),
		MaxIrrigationsPerDay:      clamp(phase.MaxIrrigationsPerDay+soil.ExtraRunsPerDay, 1, 10),
		Notes:                     phase.Notes,
	}, true
}

// Valid reports whether the three keys name a known combination.
func Valid(cropKey, phaseKey, soilKey string) bool {
	_, ok := Suggest(cropKey, phaseKey, soilKey)
	return ok
}

func findPhase(cropKey, phaseKey string) (Phase, bool) {
	for _, c := range catalog {
		if c.Key != cropKey {
			continue
		}
		for _, p := range c.Phases {
			if p.Key == phaseKey {
				return p, true
			}
		}
	}
	return Phase{}, false
}

func findSoil(key string) (Soil, bool) {
	for _, s := range soils {
		if s.Key == key {
			return s, true
		}
	}
	return Soil{}, false
}

func scale(v int32, f float64) int32 { return int32(math.Round(float64(v) * f)) }

func roundToMinute(seconds int32) int32 { return int32(math.Round(float64(seconds)/60)) * 60 }

func clamp(v, lo, hi int32) int32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
