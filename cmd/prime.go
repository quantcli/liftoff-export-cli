package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

const primeText = `liftoff-export — primer for LLM agents
======================================

WHAT IT IS
  CLI for personal Liftoff (gymbros.com) data: gym workouts with sets/
  reps/weights and recorded bodyweights.

I/O
  stdout: data only, in --format markdown (default; fitdown set notation),
          json, or csv. --format json is a JSON array, one element per row
          ('bodyweights stats' is a single-element array), except
          'routines list', which is {folders, presetsWithoutFolder}.
          --format csv is one header row plus one flat row per set /
          session / day / month, parent columns repeated; columns are the
          JSON keys in snake_case, timestamps local, absent = empty cell.
  stderr: errors, and the "no results" note. Exit 0 on success including
          empty results: [] for json, header row only for csv, nothing on
          stdout for markdown.

DATE FLAGS  (every subcommand)
  --since VALUE / --until VALUE
  VALUE: today | yesterday | YYYY-MM-DD | Nd/Nw/Nm/Ny
  See https://github.com/quantcli/common/blob/main/CONTRACT.md#3-date-flags

SUBCOMMANDS
  workouts list                Every workout in the window
  workouts show DATE           Workouts on one specific day
  workouts stats               Per-exercise PR/recent + monthly bar charts
                               Filters: --exercise NAME, --detail
  bodyweights list             Recorded bodyweights, one per line
  bodyweights stats            Current/high/low + monthly trend + plateau
  routines list                Saved workout routines (fitdown notation)
  routines show NAME-OR-ID     One routine by name (case-insensitive) or id

  Inspect any subcommand's row schema with: <subcommand> --since 1d --format json

SET UNITS  json/csv inputOne/inputTwo are raw: weights in POUNDS whatever the
  app displays, distances KILOMETRES, durations SECONDS. The exercise's
  exerciseTypes says what each holds (markdown shows distances in miles):
    WR weight/reps   AB assistance/reps   BR added-load/reps
    WD weight/km     DD km/seconds        ND -/seconds
    WB same as BR
  'workouts' and 'routines' list/show also emit weightLb and distanceKm on
  every set (csv weight_lb, distance_km): the same number under a unit-named
  key, null where the type has none. AB's weightLb is still assistance, BR's
  and WB's added load. overrideWeightUnit is the unit the app DISPLAYS for that
  exercise (null = account default); the weights stay pounds either way.
  Logged sets carry rir (reps in reserve), null when not recorded; markdown
  writes it as RPE after the set, and set types as warm-up, drop,
  failure or cool-down.

EXAMPLES
  liftoff-export workouts show today
  liftoff-export workouts stats --since 30d --format json |
    jq '.[] | select(.type == "WR") | {name, vol: ([.sessions[].volume] | add)}'
  liftoff-export bodyweights list --since 90d --format json |
    jq '[.[]] | (.[-1].weight - .[0].weight)'
  liftoff-export bodyweights stats --format json | jq '.[0].ratePerMonth'
  liftoff-export routines list --format json |
    jq '[(.presetsWithoutFolder[], .folders[].presets[]) |
        {name, exCount: (.exerciseData|length)}]'

GOTCHAS
  - Workout dates are LOCAL — 11pm workouts bucket on the day you logged them.
  - API hosts rotate; set LIFTOFF_API_BASE=https://vX-Y-Z.api.getgymbros.com
    if data calls fail with "server is deprecated".
  - Headless: set LIFTOFF_REFRESH_TOKEN to skip 'auth login' entirely (no
    token file is read or written). Required for Google Sign-In accounts,
    which have no password to type. To persist such a token to the normal
    token file instead, run 'auth import --refresh-token ...' once.
  - Bodyweight is read off Post.bodyweight (the value you entered for that
    workout). No workout that day means no bodyweight that day.
  - 'workouts stats' bins exercises by name. Renaming an exercise in
    Liftoff splits it into two summaries.
  - 'routines' are what Liftoff calls "presets" internally; the JSON
    preserves that naming (id, name, exerciseData, isFavorite, etc.).
`

var primeCmd = &cobra.Command{
	Use:   "prime",
	Short: "Print an LLM-targeted primer (one screen)",
	Long: `Print a one-screen primer aimed at LLM agents calling this CLI as a tool.
Covers I/O, the shared date flags, the subcommand menu, and a few jq
recipes. Per the quantcli contract, prime is short — anything that wants
to grow into a man page belongs in --help on the relevant subcommand or
in https://github.com/quantcli/common/blob/main/CONTRACT.md.`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := fmt.Fprint(cmd.OutOrStdout(), primeText)
		return err
	},
}

func init() {
	rootCmd.AddCommand(primeCmd)
}
