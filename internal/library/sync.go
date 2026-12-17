package library

import (
	"context"
	"sync"

	"github.com/angelospanag/goggles/internal/gog/account"
)

// concurrentPages is how many library pages are requested at once after the first.
const concurrentPages = 4

// Synced is the outcome of a library sync.
type Synced struct {
	// Changed is false when GOG's checksum matched the one given; Games is then empty.
	Changed bool
	// Checksum is what to give the next sync; empty if GOG reported none.
	Checksum string
	// AccountName is who the library belongs to.
	AccountName string
	Games       []Game
	// Pages is how many pages were fetched, to log how expensive a sync was.
	Pages int
}

// Sync fetches the owned library, unless known matches GOG's checksum, which takes one request. An
// empty known always fetches. hidden adds the products hidden on GOG.
func Sync(ctx context.Context, c *account.Client, known string, hidden bool) (Synced, error) {
	user, err := c.UserData(ctx)
	if err != nil {
		return Synced{}, err
	}
	result := Synced{Checksum: user.Checksum.Games, AccountName: user.Username}
	if known != "" && known == result.Checksum {
		return result, nil
	}

	result.Changed = true
	visible, err := fetchPages(ctx, c, false, &result)
	if err != nil {
		return Synced{}, err
	}
	// Most accounts hide nothing, and never pay for the second walk.
	if hidden && visible.HasHiddenProducts {
		if _, err := fetchPages(ctx, c, true, &result); err != nil {
			return Synced{}, err
		}
	}
	return result, nil
}

// fetchPages walks one list of products into result and returns its first page.
func fetchPages(
	ctx context.Context,
	c *account.Client,
	hidden bool,
	result *Synced,
) (account.ProductsPage, error) {
	first, err := c.FilteredProducts(ctx, 1, hidden)
	if err != nil {
		return account.ProductsPage{}, err
	}
	result.add(first)
	result.Pages++

	// A few pages at a time: fetching them one by one was most of the wait.
	for start := 2; start <= first.TotalPages; start += concurrentPages {
		batch := make([]account.ProductsPage, min(concurrentPages, first.TotalPages-start+1))
		errs := make([]error, len(batch))
		var wg sync.WaitGroup
		for i := range batch {
			wg.Go(func() { batch[i], errs[i] = c.FilteredProducts(ctx, start+i, hidden) })
		}
		wg.Wait()
		for i, page := range batch {
			if errs[i] != nil {
				return account.ProductsPage{}, errs[i]
			}
			// GOG can report more pages than it serves, so stop at the first empty one.
			result.Pages++
			if len(page.Products) == 0 {
				return first, nil
			}
			result.add(page)
		}
	}
	return first, nil
}

func (s *Synced) add(page account.ProductsPage) {
	for _, p := range page.Products {
		s.Games = append(s.Games, gameFrom(p))
	}
}
