package sonarr_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
)

// The series with the tag "anime" that are numbered in the aired order.
func Example() {
	ctx := context.Background()
	c, err := sonarr.New("http://sonarr:8989", masked.NewSecret("your-api-key"), httpclient.New(30*time.Second))
	if err != nil {
		log.Fatal(err)
	}
	info, err := c.Info(ctx) // checks the address and the key
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Sonarr %s over API %s\n", info.Version, info.API)

	tags, err := c.Tags(ctx)
	if err != nil {
		log.Fatal(err)
	}
	series, err := c.Series(ctx)
	if err != nil {
		log.Fatal(err)
	}
	anime := arrapi.TagIDs(tags, "anime")
	for i := range series {
		s := &series[i]
		if arrapi.HasAnyTag(s.Tags, anime) && s.Order.Official {
			fmt.Printf("%s (TheTVDB %d)\n", s.Title, s.IDs.TVDB)
		}
	}
}
