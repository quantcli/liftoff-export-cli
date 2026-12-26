package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var (
	statsSinceFlag    string
	statsUntilFlag    string
	statsExerciseFlag string
	statsFormatFlag   string
	statsDetailFlag   bool
)

// SessionStats holds stats for one exercise in one workout.
type SessionStats struct {
	Date       string  `json:"date"`
	Bodyweight float64 `json:"bodyweight"`
	Sets       int     `json:"sets"`
	Reps       int     `json:"reps"`
	BestWeight float64 `json:"bestWeight"`
	BestReps   int     `json:"bestReps"`
	Volume     float64 `json:"volume"`
	Duration   int     `json:"duration"`
	Distance   float64 `json:"distance"`

	exerciseType string
}

func (ss SessionStats) measuresWeight() bool {
	switch ss.exerciseType {
	case "WR", "AB", "BR", "WB":
		return true
	default:
		return false
	}
}

func (ss SessionStats) measuresDistance() bool {
	return ss.exerciseType == "DD"
}

// MarshalJSON preserves measured zeros and emits null for stats the exercise
// type does not measure, following the dispatch in sessionStats.
func (ss SessionStats) MarshalJSON() ([]byte, error) {
	out := struct {
		Date       string   `json:"date"`
		Bodyweight float64  `json:"bodyweight"`
		Sets       int      `json:"sets"`
		Reps       int      `json:"reps"`
		BestWeight *float64 `json:"bestWeight"`
		BestReps   *int     `json:"bestReps"`
		Volume     *float64 `json:"volume"`
		Duration   *int     `json:"duration"`
		Distance   *float64 `json:"distance"`
	}{
		Date:       ss.Date,
		Bodyweight: ss.Bodyweight,
		Sets:       ss.Sets,
		Reps:       ss.Reps,
	}
	if ss.measuresWeight() {
		out.BestWeight = &ss.BestWeight
		out.BestReps = &ss.BestReps
		out.Volume = &ss.Volume
	}
	if ss.measuresDistance() {
		out.Duration = &ss.Duration
		out.Distance = &ss.Distance
	}
	return json.Marshal(out)
}

// ExerciseSummary holds all sessions for one exercise.
type ExerciseSummary struct {
	Name     string         `json:"name"`
	Type     string         `json:"type"`
	Sessions []SessionStats `json:"sessions"`
}

var statsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Show per-exercise statistics across workouts",
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := validateFormat(statsFormatFlag)
		if err != nil {
			return err
		}
		since, err := parseDateValue(statsSinceFlag)
		if err != nil {
			return err
		}
		until, err := parseUntilValue(statsUntilFlag)
		if err != nil {
			return err
		}
		if printed, err := printResolvedWindow(cmd, since, until); printed || err != nil {
			return err
		}
		posts, err := fetchPosts()
		if err != nil {
			return err
		}
		posts = filterByWindow(posts, since, until)
		if statsExerciseFlag != "" {
			posts = filterExercises(posts, statsExerciseFlag)
		}
		if len(posts) == 0 {
			if format == "json" {
				return printJSON(cmd.OutOrStdout(), []ExerciseSummary{})
			}
			if format == "csv" {
				return writeStatsCSV(cmd.OutOrStdout(), nil)
			}
			// §4: no rows on stdout, notice on stderr. (#24)
			emptyNotice(cmd, "No workouts found.")
			return nil
		}

		// Sort posts oldest-first
		sort.Slice(posts, func(i, j int) bool {
			return posts[i].StartedAt < posts[j].StartedAt
		})

		summaries := buildSummaries(posts)
		if format == "json" {
			return printJSON(cmd.OutOrStdout(), summaries)
		}
		if format == "csv" {
			// Like json, csv is always the per-session rows; --detail only
			// switches the markdown renderer.
			return writeStatsCSV(cmd.OutOrStdout(), summaries)
		}
		if statsDetailFlag {
			printSummariesTextDetail(cmd.OutOrStdout(), summaries)
		} else {
			printSummariesText(cmd.OutOrStdout(), summaries)
		}
		return nil
	},
}

func init() {
	workoutsCmd.AddCommand(statsCmd)
	statsCmd.Flags().StringVar(&statsSinceFlag, "since", "", "Filter workouts on or after date (today, yesterday, YYYY-MM-DD, or Nd/Nw/Nm/Ny)")
	statsCmd.Flags().StringVar(&statsUntilFlag, "until", "", "Filter workouts through date, inclusive (today, yesterday, YYYY-MM-DD, or Nd/Nw/Nm/Ny)")
	statsCmd.Flags().StringVar(&statsExerciseFlag, "exercise", "", "Filter to exercises matching this name (word-prefix match)")
	statsCmd.Flags().StringVar(&statsFormatFlag, "format", "markdown", "Output format: markdown (default), json, or csv")
	statsCmd.Flags().BoolVar(&statsDetailFlag, "detail", false, "Show per-session breakdown")
}

func buildSummaries(posts []Post) []ExerciseSummary {
	// Preserve first-seen order
	orderMap := map[string]int{}
	dataMap := map[string]*ExerciseSummary{}

	for _, p := range posts {
		bw, _ := strconv.ParseFloat(strings.TrimSpace(p.Bodyweight), 64)
		t, _ := time.Parse(time.RFC3339Nano, p.StartedAt)
		date := t.Local().Format("2006-01-02")

		for _, e := range p.ExerciseData {
			ss := sessionStats(e, bw)
			ss.Date = date
			ss.Bodyweight = bw

			key := e.ExerciseName
			if _, exists := dataMap[key]; !exists {
				dataMap[key] = &ExerciseSummary{
					Name: e.ExerciseName,
					Type: e.ExerciseTypes,
				}
				orderMap[key] = len(orderMap)
			}
			dataMap[key].Sessions = append(dataMap[key].Sessions, ss)
		}
	}

	// Sort by first-seen order
	result := make([]ExerciseSummary, len(dataMap))
	for key, summary := range dataMap {
		result[orderMap[key]] = *summary
	}
	return result
}

func sessionStats(e ExerciseData, bw float64) SessionStats {
	ss := SessionStats{exerciseType: e.ExerciseTypes}

	for _, s := range e.SetsData {
		if s.SetType == "warmup" {
			continue
		}
		ss.Sets++

		switch e.ExerciseTypes {
		case "WR":
			weight, _ := s.InputOne.Float64()
			reps, _ := s.InputTwo.Int64()
			ss.Reps += int(reps)
			ss.Volume += weight * float64(reps)
			if weight > ss.BestWeight || (weight == ss.BestWeight && int(reps) > ss.BestReps) {
				ss.BestWeight = weight
				ss.BestReps = int(reps)
			}
		case "AB":
			assist, _ := s.InputOne.Float64()
			reps, _ := s.InputTwo.Int64()
			eff := bw - assist
			ss.Reps += int(reps)
			ss.Volume += eff * float64(reps)
			if eff > ss.BestWeight || (eff == ss.BestWeight && int(reps) > ss.BestReps) {
				ss.BestWeight = eff
				ss.BestReps = int(reps)
			}
		case "BR", "WB":
			added, _ := s.InputOne.Float64()
			reps, _ := s.InputTwo.Int64()
			eff := bw + added
			ss.Reps += int(reps)
			ss.Volume += eff * float64(reps)
			if eff > ss.BestWeight || (eff == ss.BestWeight && int(reps) > ss.BestReps) {
				ss.BestWeight = eff
				ss.BestReps = int(reps)
			}
		case "DD":
			km, _ := s.InputOne.Float64()
			secs, _ := s.InputTwo.Int64()
			ss.Reps += int(secs)
			ss.Duration += int(secs)
			ss.Distance += km
		}
	}

	return ss
}

func printSummariesText(w io.Writer, summaries []ExerciseSummary) {
	for i, ex := range summaries {
		fmt.Fprintf(w, "%s — %s\n", ex.Name, countNoun(len(ex.Sessions), "session"))

		switch ex.Type {
		case "WR", "AB", "BR", "WB":
			printWeightSummary(w, ex.Sessions)
		case "DD":
			printDurationSummary(w, ex.Sessions)
		}

		months := monthlyExerciseStats(ex.Sessions, ex.Type)
		if len(months) > 0 && ex.Type != "ND" {
			fmt.Fprintln(w)
			printExerciseBarGraph(w, months, ex.Type)
		}

		if i < len(summaries)-1 {
			fmt.Fprintln(w)
		}
	}
}

func printWeightSummary(w io.Writer, sessions []SessionStats) {
	var prIdx int
	for i, ss := range sessions {
		if ss.BestWeight > sessions[prIdx].BestWeight ||
			(ss.BestWeight == sessions[prIdx].BestWeight && ss.BestReps > sessions[prIdx].BestReps) {
			prIdx = i
		}
	}
	pr := sessions[prIdx]
	recent := sessions[len(sessions)-1]

	prDate, _ := time.Parse("2006-01-02", pr.Date)
	fmt.Fprintf(w, "  PR:     %sx%d (%s)\n", formatWeight(pr.BestWeight), pr.BestReps, prDate.Format("Jan 2006"))
	fmt.Fprintf(w, "  Recent: %sx%d\n", formatWeight(recent.BestWeight), recent.BestReps)
}

func printDurationSummary(w io.Writer, sessions []SessionStats) {
	var bestIdx int
	for i, ss := range sessions {
		if ss.Duration > sessions[bestIdx].Duration {
			bestIdx = i
		}
	}
	best := sessions[bestIdx]
	recent := sessions[len(sessions)-1]

	bestDate, _ := time.Parse("2006-01-02", best.Date)
	fmt.Fprintf(w, "  Best:   %s (%s)\n", formatDuration(best.Duration), bestDate.Format("Jan 2006"))
	fmt.Fprintf(w, "  Recent: %s\n", formatDuration(recent.Duration))
}

type monthStat struct {
	month string
	value float64
}

func monthlyExerciseStats(sessions []SessionStats, exType string) []monthStat {
	monthMap := map[string][]SessionStats{}
	for _, ss := range sessions {
		key := ss.Date[:7]
		monthMap[key] = append(monthMap[key], ss)
	}

	var months []monthStat
	for key, mSessions := range monthMap {
		var val float64
		switch exType {
		case "WR", "AB", "BR", "WB":
			for _, ss := range mSessions {
				if ss.BestWeight > val {
					val = ss.BestWeight
				}
			}
		case "DD":
			for _, ss := range mSessions {
				val += float64(ss.Duration)
			}
		}
		months = append(months, monthStat{month: key, value: val})
	}

	sort.Slice(months, func(i, j int) bool {
		return months[i].month < months[j].month
	})
	return months
}

func printExerciseBarGraph(w io.Writer, months []monthStat, exType string) {
	minVal := months[0].value
	maxVal := months[0].value
	for _, m := range months {
		if m.value < minVal {
			minVal = m.value
		}
		if m.value > maxVal {
			maxVal = m.value
		}
	}
	chartMin := minVal * 0.9

	// Determine label width for alignment
	maxLabelLen := 0
	labels := make([]string, len(months))
	for i, m := range months {
		switch exType {
		case "WR", "AB", "BR", "WB":
			labels[i] = formatWeight(m.value)
		case "DD":
			labels[i] = formatDuration(int(m.value))
		default:
			labels[i] = fmt.Sprintf("%.0f", m.value)
		}
		if len(labels[i]) > maxLabelLen {
			maxLabelLen = len(labels[i])
		}
	}

	fmtStr := fmt.Sprintf("  %%s  %%%ds %%s\n", maxLabelLen)
	for i, m := range months {
		barLen := scaledBarLength(m.value, chartMin, maxVal, 40)
		fmt.Fprintf(w, fmtStr, m.month, labels[i], strings.Repeat("█", barLen))
	}
}

func formatDuration(totalSecs int) string {
	if totalSecs >= 3600 {
		h := totalSecs / 3600
		m := (totalSecs % 3600) / 60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, m)
	}
	m := totalSecs / 60
	s := totalSecs % 60
	if s == 0 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func printSummariesTextDetail(w io.Writer, summaries []ExerciseSummary) {
	for i, ex := range summaries {
		fmt.Fprintf(w, "%s — %s\n", ex.Name, countNoun(len(ex.Sessions), "session"))
		for _, ss := range ex.Sessions {
			fmt.Fprintf(w, "  %s  BW=%.0f  %s  %s", ss.Date, ss.Bodyweight,
				countNoun(ss.Sets, "set"), countNoun(ss.Reps, "rep"))
			if ss.BestWeight > 0 {
				fmt.Fprintf(w, "  %sx%d", formatWeight(ss.BestWeight), ss.BestReps)
			}
			if ss.Volume > 0 {
				fmt.Fprintf(w, "  vol=%.0f", ss.Volume)
			}
			fmt.Fprintln(w)
		}
		if i < len(summaries)-1 {
			fmt.Fprintln(w)
		}
	}
}

// statsCSVHeader is the column set for `workouts stats --format csv`: the
// ExerciseSummary and SessionStats JSON keys in snake_case.
var statsCSVHeader = []string{
	"name", "type",
	"date", "bodyweight", "sets", "reps",
	"best_weight", "best_reps", "volume", "duration", "distance",
}

// writeStatsCSV renders summaries as one row per exercise session, with
// the exercise name and type repeated on each row. The five trailing
// columns contain measured values, including zero, when the exercise type
// measures that stat; otherwise JSON emits null and CSV leaves the cell empty.
// bodyweight is likewise empty when the workout recorded none — SessionStats
// holds 0 for that case, which a spreadsheet would average as a real weight.
func writeStatsCSV(w io.Writer, summaries []ExerciseSummary) error {
	var rows [][]string
	for _, ex := range summaries {
		for _, ss := range ex.Sessions {
			var bestWeight, bestReps, volume, duration, distance string
			if ss.measuresWeight() {
				bestWeight = csvFloat(ss.BestWeight)
				bestReps = strconv.Itoa(ss.BestReps)
				volume = csvFloat(ss.Volume)
			}
			if ss.measuresDistance() {
				duration = strconv.Itoa(ss.Duration)
				distance = csvFloat(ss.Distance)
			}
			rows = append(rows, []string{
				ex.Name,
				ex.Type,
				ss.Date,
				csvOmitZeroFloat(ss.Bodyweight),
				strconv.Itoa(ss.Sets),
				strconv.Itoa(ss.Reps),
				bestWeight,
				bestReps,
				volume,
				duration,
				distance,
			})
		}
	}
	return writeCSV(w, statsCSVHeader, rows)
}
