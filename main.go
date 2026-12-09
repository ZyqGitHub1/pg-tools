package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// version is overridden at build time with -ldflags "-X main.version=<tag>".
var version = "0.1.0"

func main() {
	dsn := flag.String("dsn", os.Getenv("DATABASE_URL"), "PostgreSQL connection string (default: $DATABASE_URL)")
	apply := flag.Bool("apply", false, "commit the deletes; without it the chain runs in a transaction, then rolls back")
	analyze := flag.Bool("analyze", false, "count the rows that would be deleted without writing anything (plan strategy)")
	yes := flag.Bool("yes", false, "skip the [y/N] confirmation (only matters with --apply)")
	maxStatements := flag.Int("max-statements", 1000, "hard cap on executed DELETE statements, guards against foreign key cycles")
	strategy := flag.String("strategy", "plan", "cascade strategy: plan (topological FK snapshot) or detail (parse the FK error detail, like the original TS script)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, `usage: pg-tools [OPTION]... <table> <column> <value>

Deletes the rows matching <column> = <value> plus every row that blocks it
through a foreign key, in one transaction. Everything is rolled back unless
--apply is given; --analyze only counts and writes nothing.

  --dsn=DSN            PostgreSQL connection string (default: $DATABASE_URL)
  --strategy=MODE      plan (default) or detail
  --apply              commit the deletes
  --analyze            count without writing; plan strategy only
  --yes                skip the [y/N] confirmation
  --max-statements=N   DELETE statement cap (default 1000)
  --version            print the version and exit
  --help               print this help

Both --flag=VALUE and --flag VALUE are accepted; -- ends option parsing.
`)
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("pg-tools " + version)
		return
	}
	if flag.NArg() != 3 || *dsn == "" {
		flag.Usage()
		os.Exit(2)
	}
	if *strategy != "plan" && *strategy != "detail" {
		fmt.Fprintf(os.Stderr, "unknown --strategy %q, want plan or detail\n", *strategy)
		os.Exit(2)
	}
	if *analyze && *apply {
		fmt.Fprintln(os.Stderr, "--analyze and --apply are mutually exclusive")
		os.Exit(2)
	}
	if *analyze && *strategy != "plan" {
		fmt.Fprintln(os.Stderr, "--analyze only works with --strategy plan")
		os.Exit(2)
	}
	if *apply && !*yes && !confirm(os.Stdin, os.Stderr, flag.Arg(0), flag.Arg(1), flag.Arg(2)) {
		fmt.Fprintln(os.Stderr, "aborted, nothing deleted")
		os.Exit(1)
	}

	mode := modeApply
	if *analyze {
		mode = modeAnalyze
	} else if !*apply {
		mode = modeDryRun
	}
	err := run(context.Background(), *dsn, flag.Arg(0), flag.Arg(1), flag.Arg(2), *strategy, mode, *maxStatements)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// confirm asks before committing; anything but y/yes, including EOF on a
// non-interactive stdin, is a no.
func confirm(r io.Reader, out io.Writer, table, column, value string) bool {
	fmt.Fprintf(out, "delete %s where %s = %s and every row blocking it? [y/N] ", table, column, value)
	var answer string
	if _, err := fmt.Fscanln(r, &answer); err != nil {
		return false
	}
	answer = strings.ToLower(answer)
	return answer == "y" || answer == "yes"
}

// mode selects what run does after building the plan.
type mode int

const (
	modeApply   mode = iota // commit the deletes
	modeDryRun              // delete inside the transaction, then roll back
	modeAnalyze             // only count, never write
)

func run(ctx context.Context, dsn, table, column, value, strategy string, m mode, maxStatements int) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)

	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) // no-op once committed

	edges, index, err := loadFKs(ctx, tx)
	if err != nil {
		return err
	}
	if strategy == "plan" || m == modeAnalyze {
		if table, err = qualifyTable(ctx, tx, table); err != nil {
			return err
		}
	}
	c := &cascader{tx: tx, budget: maxStatements, counts: map[string]int64{}, fks: index}
	if m == modeAnalyze {
		p, err := buildPlan(table, column, value, edges)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "delete order: %s\n", strings.Join(p.order, ", "))
		if err := c.analyze(ctx, p); err != nil {
			return err
		}
	} else if strategy == "detail" {
		fmt.Fprintln(os.Stderr, "strategy: detail")
		if err := c.deleteByDetail(ctx, table, column, value); err != nil {
			return err
		}
	} else {
		p, err := buildPlan(table, column, value, edges)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "delete order: %s\n", strings.Join(p.order, ", "))
		if err := c.run(ctx, p); err != nil {
			return err
		}
	}

	var total int64
	tables := make([]string, 0, len(c.counts))
	for t, n := range c.counts {
		tables = append(tables, t)
		total += n
	}
	sort.Strings(tables)
	for _, t := range tables {
		fmt.Printf("%-40s %d\n", t, c.counts[t])
	}

	switch m {
	case modeAnalyze:
		fmt.Printf("analyze: %d rows would be deleted, nothing written\n", total)
		return nil
	case modeDryRun:
		if err := tx.Rollback(ctx); err != nil {
			return err
		}
		fmt.Printf("dry run: rolled back, %d rows would be deleted\n", total)
		return nil
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Printf("deleted %d rows\n", total)
	return nil
}
