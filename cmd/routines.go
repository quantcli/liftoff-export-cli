package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/quantcli/liftoff-export-cli/internal/client"
	"github.com/spf13/cobra"
)

// Preset mirrors a Liftoff fitnessService preset (what the app calls a saved
// workout template; users call them "routines"). The field names match the
// upstream JSON so `--format json | jq` reads naturally against API docs.
type Preset struct {
	ID             string                `json:"id"`
	CreatedAt      string                `json:"createdAt"`
	UserID         string                `json:"userId"`
	Name           string                `json:"name"`
	Image          *string               `json:"image"`
	MarketPresetID *string               `json:"marketPresetId"`
	BookmarkID     string                `json:"bookmarkId"`
	Completed      int                   `json:"completed"`
	AvgDuration    int                   `json:"avgDuration"`
	IsFavorite     bool                  `json:"isFavorite"`
	FolderID       *string               `json:"folderId"`
	ExerciseData   []PresetExerciseData  `json:"exerciseData"`
}

// PresetExerciseData mirrors an entry in a preset's exerciseData array.
// Shape parallels workouts.ExerciseData, with the additional preset linkage
// fields (presetCuid, exerciseDataId on sets).
type PresetExerciseData struct {
	ID                 string           `json:"id"`
	PresetCUID         string           `json:"presetCuid"`
	ExerciseIndex      int              `json:"exerciseIndex"`
	ExerciseName       string           `json:"exerciseName"`
	ExerciseID         string           `json:"exerciseId"`
	ExerciseTypes      string           `json:"exerciseTypes"`
	Superset           *string          `json:"superset"`
	OverrideWeightUnit *string          `json:"overrideWeightUnit"`
	ExerciseCUID       *string          `json:"exerciseCuid"`
	MarketExerciseCUID *string          `json:"marketExerciseCuid"`
	ExerciseNotes      *string          `json:"exerciseNotes"`
	SetsData           []PresetSetData  `json:"setsData"`
}

type PresetSetData struct {
	ID             string      `json:"id"`
	ExerciseDataID string      `json:"exerciseDataId"`
	SetIndex       int         `json:"setIndex"`
	SetType        string      `json:"setType"`
	InputOne       json.Number `json:"inputOne"`
	InputTwo       json.Number `json:"inputTwo"`
}

// presetSetDataWithUnits is the routine counterpart of setDataWithUnits:
// same siblings, same dispatch. The app converts a routine's weights to
// pounds on save exactly as it does a logged workout's, so a non-null
// overrideWeightUnit does not change the unit of inputOne. (#85)
type presetSetDataWithUnits struct {
	PresetSetData
	WeightLb   *json.Number `json:"weightLb"`
	DistanceKm *json.Number `json:"distanceKm"`
}

// MarshalJSON replaces setsData with the unit-decorated form; see
// ExerciseData.MarshalJSON.
func (e PresetExerciseData) MarshalJSON() ([]byte, error) {
	type alias PresetExerciseData
	sets := make([]presetSetDataWithUnits, 0, len(e.SetsData))
	for _, s := range e.SetsData {
		weightLb, distanceKm := setUnitFields(e.ExerciseTypes, s.InputOne, s.InputTwo)
		sets = append(sets, presetSetDataWithUnits{s, weightLb, distanceKm})
	}
	return json.Marshal(struct {
		alias
		SetsData []presetSetDataWithUnits `json:"setsData"`
	}{alias(e), sets})
}

// Folder is a Liftoff routine folder — a labeled group of presets in the
// app's Routines tab. The nested Presets array contains the full Preset
// objects (each with folderId pointing back to this folder).
type Folder struct {
	ID           string   `json:"id"`
	CreatedAt    string   `json:"createdAt"`
	UserID       string   `json:"userId"`
	Name         string   `json:"name"`
	PresetsOrder []string `json:"presetsOrder"`
	Presets      []Preset `json:"presets"`
}

// presetsResponse is the top-level shape of fitnessService.fetchUserPresetsWithFolders.
// PresetsWithoutFolder are what the Liftoff app surfaces under "My Routines"
// (the implicit ungrouped section); folder Presets are surfaced under their
// folder name. Both rendering paths share the same Preset shape.
type presetsResponse struct {
	Folders              []Folder `json:"folders"`
	PresetsWithoutFolder []Preset `json:"presetsWithoutFolder"`
}

// unfiledLabel is the section title we use for PresetsWithoutFolder in
// markdown output. Matches the Liftoff app's UI label so a user comparing
// terminal output to the app sees the same heading.
const unfiledLabel = "My Routines"

var routinesCmd = &cobra.Command{
	Use:   "routines",
	Short: "Saved workout routine (preset) commands",
	Long: `Routines are reusable workout templates saved in the Liftoff app.
The upstream API calls them "presets"; the JSON output preserves that
naming. The fitdown markdown renderer treats a routine the same way it
treats a logged workout.`,
}

var routinesListFormatFlag string

var routinesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all your saved routines",
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := validateFormat(routinesListFormatFlag)
		if err != nil {
			return err
		}
		resp, err := fetchPresets()
		if err != nil {
			return err
		}
		if format == "json" {
			return printJSON(cmd.OutOrStdout(), resp)
		}
		if format == "csv" {
			return writeRoutinesCSV(cmd.OutOrStdout(), routineCSVRows(resp))
		}
		return renderRoutinesFitdown(cmd.OutOrStdout(), resp)
	},
}

var routinesShowFormatFlag string

var routinesShowCmd = &cobra.Command{
	Use:   "show <name-or-id>",
	Short: "Show one routine by name (case-insensitive exact match) or by id",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := validateFormat(routinesShowFormatFlag)
		if err != nil {
			return err
		}
		resp, err := fetchPresets()
		if err != nil {
			return err
		}
		match, err := pickPreset(resp, args[0])
		if err != nil {
			return err
		}
		if format == "json" {
			return printJSON(cmd.OutOrStdout(), []Preset{*match})
		}
		if format == "csv" {
			return writeRoutinesCSV(cmd.OutOrStdout(), presetCSVRows(*match, folderNameFor(resp, *match)))
		}
		// `show` emits a single routine without any section heading —
		// the routine name is enough context for a one-off lookup.
		return renderOnePreset(cmd.OutOrStdout(), *match, "#")
	},
}

func fetchPresets() (*presetsResponse, error) {
	c := client.New()
	var resp presetsResponse
	if err := c.Query("fitnessService.fetchUserPresetsWithFolders", nil, &resp); err != nil {
		return nil, err
	}
	normalizePresetsResponse(&resp)
	return &resp, nil
}

// normalizePresetsResponse allocates every nil slice reachable from the
// upstream response, so --format json emits `[]` and never `null` —
// CONTRACT §4 record shape: "An empty collection is `[]`, never
// `null`". The two top-level slices were already normalized here (an
// empty account); the nested ones were not, so a routine saved with no
// exercises emitted `"exerciseData": null`, and an exercise added
// without target sets emitted `"setsData": null`.
//
// See normalizePostCollections in workouts.go for why the nested case
// matters as much as the top-level one.
func normalizePresetsResponse(resp *presetsResponse) {
	if resp.Folders == nil {
		resp.Folders = []Folder{}
	}
	if resp.PresetsWithoutFolder == nil {
		resp.PresetsWithoutFolder = []Preset{}
	}
	for i := range resp.PresetsWithoutFolder {
		normalizePresetCollections(&resp.PresetsWithoutFolder[i])
	}
	for i := range resp.Folders {
		f := &resp.Folders[i]
		if f.PresetsOrder == nil {
			f.PresetsOrder = []string{}
		}
		if f.Presets == nil {
			f.Presets = []Preset{}
		}
		for j := range f.Presets {
			normalizePresetCollections(&f.Presets[j])
		}
	}
}

// normalizePresetCollections is normalizePresetsResponse's per-routine
// half. allPresets and pickPreset copy Preset values out of the response
// after this has run, and a copied slice header keeps pointing at the
// allocated backing array, so `routines show` inherits the fix.
func normalizePresetCollections(p *Preset) {
	if p.ExerciseData == nil {
		p.ExerciseData = []PresetExerciseData{}
	}
	for i := range p.ExerciseData {
		if p.ExerciseData[i].SetsData == nil {
			p.ExerciseData[i].SetsData = []PresetSetData{}
		}
	}
}

// allPresets flattens both unfiled and foldered presets into one slice for
// lookup. Used by pickPreset so `routines show "Valley Creek 1"` finds a
// routine regardless of whether it lives in a folder.
func allPresets(resp *presetsResponse) []Preset {
	out := make([]Preset, 0, len(resp.PresetsWithoutFolder))
	out = append(out, resp.PresetsWithoutFolder...)
	for _, f := range resp.Folders {
		out = append(out, f.Presets...)
	}
	return out
}

// pickPreset resolves a `show` argument to exactly one preset across the
// full account (unfiled + foldered). Match order: (1) case-insensitive
// exact name match, (2) exact id match. Multiple name-matches return an
// error so the caller can disambiguate by id.
func pickPreset(resp *presetsResponse, arg string) (*Preset, error) {
	presets := allPresets(resp)
	target := strings.ToLower(strings.TrimSpace(arg))
	var nameHits []Preset
	for _, p := range presets {
		if strings.ToLower(p.Name) == target {
			nameHits = append(nameHits, p)
		}
	}
	if len(nameHits) == 1 {
		return &nameHits[0], nil
	}
	if len(nameHits) > 1 {
		ids := make([]string, 0, len(nameHits))
		for _, p := range nameHits {
			ids = append(ids, p.ID)
		}
		return nil, fmt.Errorf("multiple routines named %q — disambiguate by id: %s", arg, strings.Join(ids, ", "))
	}
	for i := range presets {
		if presets[i].ID == arg {
			return &presets[i], nil
		}
	}
	return nil, fmt.Errorf("no routine matches %q", arg)
}

// renderRoutinesFitdown renders the full account: a "# My Routines" H1 with
// each unfiled preset as an H2 underneath, then "# <FolderName>" H1 per
// folder with its foldered presets as H2. "---" rules separate sibling
// routines and section boundaries. Favorite routines are marked with a
// star; per-exercise notes are appended in parens so cues like "Left Only"
// aren't rendered as a markdown heading by mistake.
func renderRoutinesFitdown(w io.Writer, resp *presetsResponse) error {
	first := true
	emitSection := func(heading string, presets []Preset) {
		if len(presets) == 0 {
			return
		}
		if !first {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "---")
			fmt.Fprintln(w)
		}
		first = false
		fmt.Fprintf(w, "# %s\n", heading)
		for i, p := range presets {
			if i > 0 {
				fmt.Fprintln(w)
				fmt.Fprintln(w, "---")
			}
			fmt.Fprintln(w)
			renderOnePreset(w, p, "##")
		}
	}
	emitSection(unfiledLabel, resp.PresetsWithoutFolder)
	for _, f := range resp.Folders {
		emitSection(f.Name, f.Presets)
	}
	return nil
}

// renderOnePreset prints a single preset under the given heading marker
// (e.g. "##" inside a folder section, "#" for `routines show` where the
// routine has no enclosing section). Body format (exercises, set lines,
// note parens) is identical regardless of caller.
func renderOnePreset(w io.Writer, p Preset, headingMarker string) error {
	star := ""
	if p.IsFavorite {
		star = " ★"
	}
	fmt.Fprintf(w, "%s Routine: %s%s\n", headingMarker, p.Name, star)
	for _, ex := range p.ExerciseData {
		fmt.Fprintln(w)
		name := ex.ExerciseName
		if ex.ExerciseNotes != nil && *ex.ExerciseNotes != "" {
			name = fmt.Sprintf("%s (%s)", name, *ex.ExerciseNotes)
		}
		fmt.Fprintln(w, name)
		// An exercise added to a routine but never given target sets/reps
		// arrives as one (or more) all-zero placeholder sets. Rendering them
		// as `0@0` / `0@+0` / `0:00` looks like nonsense data; suppress the
		// set lines but keep the exercise name so the LLM-agent reader still
		// sees that the exercise is part of the routine.
		if allSetsAreZero(ex.SetsData) {
			continue
		}
		var lines []string
		for _, s := range ex.SetsData {
			lines = append(lines, fitdownSetLine(ex.ExerciseTypes, s.InputOne, s.InputTwo)+fitdownSetNote(s.SetType, nil))
		}
		// Compress consecutive identical lines into Nx... notation.
		for i := 0; i < len(lines); {
			j := i + 1
			for j < len(lines) && lines[j] == lines[i] {
				j++
			}
			if n := j - i; n > 1 {
				fmt.Fprintf(w, "%dx%s\n", n, lines[i])
			} else {
				fmt.Fprintln(w, lines[i])
			}
			i = j
		}
	}
	return nil
}

// allSetsAreZero reports whether every set in the slice has both inputs == 0.
// Used to detect placeholder sets in routines (an exercise added but never
// given a target) and an empty `ND` time entry in either renderer.
func allSetsAreZero(sets []PresetSetData) bool {
	if len(sets) == 0 {
		return true
	}
	for _, s := range sets {
		a, _ := s.InputOne.Float64()
		b, _ := s.InputTwo.Float64()
		if a != 0 || b != 0 {
			return false
		}
	}
	return true
}

// fitdownSetLine renders one set line in fitdown notation. Shared by the
// workouts and routines renderers — both receive the same `exerciseTypes`
// tag from Liftoff and emit identical notation. The fitdown spec only
// documents `${reps}@${poundage}` and `Nx` compression; everything else
// (WR/BR/WB/AB/WD/DD/ND mapping, the `+`/`-` weight prefixes, the bodyweight
// simplification below) is our extension.
//
// Simplification: when a WR/BR/WB/AB set's weight component is 0 — i.e. a
// bodyweight rep with no extra load or assistance — we drop the `@…`
// suffix and emit just the rep count. "5" is clearer than "5@+0".
func fitdownSetLine(exTypes string, inputOne, inputTwo json.Number) string {
	weightZero := func() bool {
		v, _ := inputOne.Float64()
		return v == 0
	}
	switch exTypes {
	case "WR":
		if weightZero() {
			return fmt.Sprintf("%s", inputTwo)
		}
		return fmt.Sprintf("%s@%s", inputTwo, inputOne)
	case "AB":
		if weightZero() {
			return fmt.Sprintf("%s", inputTwo)
		}
		return fmt.Sprintf("%s@-%s", inputTwo, inputOne)
	case "BR", "WB":
		if weightZero() {
			return fmt.Sprintf("%s", inputTwo)
		}
		return fmt.Sprintf("%s@+%s", inputTwo, inputOne)
	case "WD":
		km, _ := inputTwo.Float64()
		return fmt.Sprintf("%slb %.3fmi", inputOne, km/1.60934)
	case "DD":
		secs, _ := inputTwo.Int64()
		km, _ := inputOne.Float64()
		return fmt.Sprintf("%.2fmi %d:%02d", km/1.60934, secs/60, secs%60)
	case "ND":
		secs, _ := inputTwo.Int64()
		return fmt.Sprintf("%d:%02d", secs/60, secs%60)
	default:
		return fmt.Sprintf("[%s] %s %s", exTypes, inputOne, inputTwo)
	}
}

// fitdownSetNote renders the set type and effort as the free-text note the
// fitdown spec allows after a set ("5@255 TOUGH"), with a leading space, or ""
// for a normal set with no recorded effort. The words are ours: the spec
// gives notes no structure.
//
// Effort is written as RPE because a bare "2" would not say which scale it is
// on. The app's picker only offers 0–4 reps in reserve, which it maps to RPE
// 10–6; anything else is written as the raw RIR rather than guessed at.
func fitdownSetNote(setType string, rir *json.Number) string {
	var note string
	switch setType {
	case "", "normal":
	case "warmup":
		note = " warm-up"
	case "cooldown": // spelling assumed: newer apps offer the type, no sample seen yet
		note = " cool-down"
	default: // drop, failure, or a type this CLI does not know yet
		note = " " + setType
	}
	if rir != nil {
		if v, err := rir.Float64(); err == nil && v >= 0 && v <= 4 {
			note += fmt.Sprintf(" RPE %g", 10-v)
		} else {
			note += fmt.Sprintf(" RIR %s", *rir)
		}
	}
	return note
}

func init() {
	routinesCmd.AddCommand(routinesListCmd)
	routinesCmd.AddCommand(routinesShowCmd)
	routinesListCmd.Flags().StringVar(&routinesListFormatFlag, "format", "markdown",
		"Output format: markdown (default, fitdown-style), json, or csv")
	routinesShowCmd.Flags().StringVar(&routinesShowFormatFlag, "format", "markdown",
		"Output format: markdown (default, fitdown-style), json, or csv")
}

// routinesCSVHeader is the column set for `routines list|show --format
// csv`: the Preset, PresetExerciseData and PresetSetData JSON keys in
// snake_case, plus folder_name from the enclosing Folder.
//
// Unlike workouts, the preset JSON carries upstream bookkeeping that is
// noise in a spreadsheet — userId, image, bookmarkId, the market/cuid
// linkage ids and the per-exercise and per-set row ids — so those are
// left to --format json. withings-export-cli curates its csv columns the
// same way.
var routinesCSVHeader = []string{
	"folder_id", "folder_name",
	"id", "name", "created_at", "is_favorite", "completed", "avg_duration",
	"exercise_index", "exercise_name", "exercise_id", "exercise_types",
	"superset", "override_weight_unit", "exercise_notes",
	"set_index", "set_type", "input_one", "input_two",
	"weight_lb", "distance_km",
}

func writeRoutinesCSV(w io.Writer, rows [][]string) error {
	return writeCSV(w, routinesCSVHeader, rows)
}

// routineCSVRows flattens the whole account in the order the markdown
// renderer walks it: unfiled routines first, then each folder's.
func routineCSVRows(resp *presetsResponse) [][]string {
	var rows [][]string
	for _, p := range resp.PresetsWithoutFolder {
		rows = append(rows, presetCSVRows(p, "")...)
	}
	for _, f := range resp.Folders {
		for _, p := range f.Presets {
			rows = append(rows, presetCSVRows(p, f.Name)...)
		}
	}
	return rows
}

// folderNameFor returns the name of the folder p lives in, or "" when it
// is unfiled. ("My Routines" is the markdown heading for that section,
// not data, so it is not written into the csv.)
func folderNameFor(resp *presetsResponse, p Preset) string {
	if p.FolderID == nil {
		return ""
	}
	for _, f := range resp.Folders {
		if f.ID == *p.FolderID {
			return f.Name
		}
	}
	return ""
}

// presetCSVRows renders one routine as one row per set, with the routine
// and exercise columns repeated. A routine with no exercises, or an
// exercise with no sets, still gets one row with the deeper columns
// empty. Placeholder all-zero sets are written as-is: the markdown
// renderer hides them for readability, but csv, like json, is the data.
func presetCSVRows(p Preset, folderName string) [][]string {
	routine := []string{
		csvStrPtr(p.FolderID),
		folderName,
		p.ID,
		p.Name,
		csvLocalTime(p.CreatedAt),
		strconv.FormatBool(p.IsFavorite),
		strconv.Itoa(p.Completed),
		strconv.Itoa(p.AvgDuration),
	}
	if len(p.ExerciseData) == 0 {
		return [][]string{csvPad(routine, len(routinesCSVHeader))}
	}
	var rows [][]string
	for _, e := range p.ExerciseData {
		exercise := append(append([]string{}, routine...),
			strconv.Itoa(e.ExerciseIndex),
			e.ExerciseName,
			e.ExerciseID,
			e.ExerciseTypes,
			csvStrPtr(e.Superset),
			csvStrPtr(e.OverrideWeightUnit),
			csvStrPtr(e.ExerciseNotes),
		)
		if len(e.SetsData) == 0 {
			rows = append(rows, csvPad(exercise, len(routinesCSVHeader)))
			continue
		}
		for _, s := range e.SetsData {
			weightLb, distanceKm := setUnitFields(e.ExerciseTypes, s.InputOne, s.InputTwo)
			rows = append(rows, append(append([]string{}, exercise...),
				strconv.Itoa(s.SetIndex),
				s.SetType,
				s.InputOne.String(),
				s.InputTwo.String(),
				csvNumberPtr(weightLb),
				csvNumberPtr(distanceKm),
			))
		}
	}
	return rows
}
