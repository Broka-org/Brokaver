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
	flag.Parse()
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
