package render

import (
	"fmt"
	"io"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/text"
)

// Stats prints Stats: the total, then each source with usage.
func Stats(w io.Writer, s *collected.Stats) error {
	since := s.Window.Start.In(time.Local).Format("Jan 2 15:04")
	if _, err := fmt.Fprintf(w, "%s at API price across %d sessions since %s\n", moneyRange(s.LowUSD, s.HighUSD), s.Sessions, since); err != nil {
		return err
	}
	for _, source := range config.Sources {
		g := s.BySource[source]
		if g.Sessions == 0 {
			continue
		}
		if _, err := fmt.Fprintf(w, "  %-8s %s, %d sessions\n", source, moneyRange(g.LowUSD, g.HighUSD), g.Sessions); err != nil {
			return err
		}
	}
	switch {
	case s.UnpricedRecords > 0 && s.CatalogUnavailable:
		if _, err := fmt.Fprintf(w, "%d usage records are not counted: the price catalog is unavailable (no network and no cached prices).\n", s.UnpricedRecords); err != nil {
			return err
		}
	case s.UnpricedRecords > 0:
		if _, err := fmt.Fprintf(w, "%d usage records have no published price and are not counted.\n", s.UnpricedRecords); err != nil {
			return err
		}
	}
	if c := s.Catalog; c != nil && c.Stale && c.TakenAt != nil {
		if _, err := fmt.Fprintf(w, "Prices from %s.\n", text.Date(*c.TakenAt)); err != nil {
			return err
		}
	}
	if s.UnreadableFiles > 0 {
		if _, err := fmt.Fprintf(w, "%d history files could not be read and are not counted.\n", s.UnreadableFiles); err != nil {
			return err
		}
	}
	return nil
}
