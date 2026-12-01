package main

import (
	"fmt"
	"os"

	"github.com/ScreenStaring/shopify-dev-tools/cmd/admin"
	appcmd "github.com/ScreenStaring/shopify-dev-tools/cmd/app"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/charges"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/collections"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/companies"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/customers"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/draftorders"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/gql"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/inventory"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/locations"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/metafields"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/metaobjects"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/orders"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/products"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/purchaseorders"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/scripttags"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/shop"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/themes"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/webhooks"
	"github.com/urfave/cli/v2"
)

const version = "0.1.6"

func main() {
	app := &cli.App{
		Name:                   "sdt",
		Usage:                  "Shopify Development Tools",
		Version:                version,
		UseShortOptionHandling: true,
		Commands: []*cli.Command{
			&admin.Cmd,
			&appcmd.Cmd,
			&charges.Cmd,
			&collections.Cmd,
			&companies.Cmd,
			&draftorders.Cmd,
			&inventory.Cmd,
			&locations.Cmd,
			&metafields.Cmd,
			&metaobjects.Cmd,
			&orders.Cmd,
			&products.Cmd,
			&purchaseorders.Cmd,
			&gql.Cmd,
			&shop.Cmd,
			&customers.Cmd,
			&scripttags.Cmd,
			&themes.Cmd,
			&webhooks.Cmd,
		},
	}

	err := app.Run(os.Args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}
