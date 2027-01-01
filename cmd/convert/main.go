package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	"broka/internal/store"
	"broka/internal/transfer"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	export := flag.String("export", "", "xenforo or phpbb, writes JSONL to stdout")
	prefix := flag.String("prefix", "", "MySQL table prefix")
	apply := flag.Bool("apply", false, "commit the import (default: rollback)")
	source := flag.String("source", "", "stable source ID for JSONL stdin")
	snapshot := flag.Bool("snapshot", false, "seal a read-only Broka snapshot from BROKA_SOURCE_URL")
	archive := flag.String("archive", "", "Broka snapshot directory (merge into DATABASE_URL by default)")
	key := flag.String("archive-key", "", "path to separate archive key file")
	extract := flag.String("extract", "", "recover binary COPY files into a new private directory")
	review := flag.String("review", "", "approved digest from the preview")
	flag.Parse()
	if *snapshot || *archive != "" || *extract != "" || *key != "" || *review != "" {
		if *archive == "" || *source == "" || *key == "" || *export != "" || (*snapshot || *extract != "") && *apply || *snapshot && *extract != "" {
			return fmt.Errorf("specify one mode with -source, -archive and -archive-key")
		}
		if *snapshot {
			digest, e := transfer.Snapshot(ctx, os.Getenv("BROKA_SOURCE_URL"), *source, *archive, *key)
			if e == nil {
				fmt.Printf("snapshot=%s\n", digest)
			}
			return e
		}
		if *extract != "" {
			return transfer.Extract(*archive, *key, *source, *extract)
		}
		if os.Getenv("DATABASE_URL") == "" {
			return fmt.Errorf("merge requires DATABASE_URL")
		}
		pool, e := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
		if e != nil {
			return e
		}
		defer pool.Close()
		stats, e := transfer.Merge(ctx, pool, *source, *archive, *key, *review, *apply)
		if e == nil {
			fmt.Printf("commit=%v digest=%s inserted=%d preserved=%d renamed=%d email_aliases=%d staff_reset=%d already=%v\n", *apply, stats.Digest, stats.Imported, stats.Archived, stats.Renamed, stats.Aliases, stats.Demoted, stats.Already)
		}
		return e
	}
	if *export != "" {
		if *apply || *source != "" || os.Getenv("MYSQL_DSN") == "" {
			return fmt.Errorf("export requires MYSQL_DSN and no import flags")
		}
		return transfer.Export(ctx, os.Getenv("MYSQL_DSN"), *export, *prefix, os.Stdout)
	}
	if *source == "" || os.Getenv("DATABASE_URL") == "" {
		return fmt.Errorf("import needs -source and DATABASE_URL")
	}
	pool, err := store.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()
	s, err := transfer.Import(ctx, pool, *source, os.Stdin, *apply)
	if err == nil {
		fmt.Fprintf(os.Stderr, "commit=%v read=%d new=%d skipped=%d\n", *apply, s.Read, s.Inserted, s.Skipped)
	}
	return err
}
