package products

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/cheynewallace/tabby"
	"github.com/urfave/cli/v2"

	"github.com/ScreenStaring/shopify-dev-tools/cmd"
	"github.com/ScreenStaring/shopify-dev-tools/cmd/products/gql"
)

type importVariantResult struct {
	ID  string `json:"id"`
	SKU string `json:"sku"`
}

type importResult struct {
	Row      int                   `json:"row"`
	Handle   string                `json:"handle,omitempty"`
	ID       string                `json:"id"`
	Variants []importVariantResult `json:"variants,omitempty"`
	Status   string                `json:"status"`
	Errors   []string              `json:"errors,omitempty"`
	Err      error                 `json:"-"`
}

func buildImportJSONResults(results []importResult) ([]importResult, int) {
	jsonResults := make([]importResult, len(results))
	var failures int

	for i, r := range results {
		item := r
		item.Status = "ok"

		if r.Err != nil {
			failures++
			item.Status = "error"
			item.Errors = []string{r.Err.Error()}
		} else if len(r.Errors) > 0 {
			failures++
			item.Status = "error"
		}

		jsonResults[i] = item
	}

	return jsonResults, failures
}

func importProductResult(product importProductInput, productSet func(map[string]interface{}) (*gql.ProductSetResult, error)) importResult {
	res := importResult{
		Row:    product.Row,
		Handle: product.Input.Handle,
	}

	b, err := json.Marshal(product)
	if err != nil {
		res.Err = err
		return res
	}

	var variables map[string]interface{}
	if err := json.Unmarshal(b, &variables); err != nil {
		res.Err = err
		return res
	}

	result, err := productSet(variables)
	if err != nil {
		res.Err = err
		return res
	}

	res.ID = strings.TrimPrefix(result.ProductID, "gid://shopify/Product/")
	if res.Handle == "" {
		res.Handle = result.Handle
	}
	for _, v := range result.Variants {
		res.Variants = append(res.Variants, importVariantResult{
			ID:  strings.TrimPrefix(v.ID, "gid://shopify/ProductVariant/"),
			SKU: v.SKU,
		})
	}
	res.Errors = result.UserErrors

	return res
}

func syncImportProducts(c *cli.Context) error {
	if c.NArg() < 1 {
		return fmt.Errorf("CSV file path required")
	}

	csvFile := c.Args().First()
	shop := c.String("shop")
	token := cmd.LookupAccessToken(shop, c.String("access-token"))
	options := map[string]interface{}{}
	parallel := c.Int("parallel")
	jsonOutput := c.Bool("json")

	out := os.Stdout
	if jsonOutput {
		out = os.Stderr
	}

	locations, err := gql.FetchLocations(shop, token, options)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Parsing %s...\n", csvFile)

	products, err := parseCSV(csvFile, locations)
	if err != nil {
		return err
	}

	if len(products) == 0 {
		return fmt.Errorf("No products found in CSV. Does the identifier column exist?")
	}

	setProductIdentifiers(products, c.String("identify-by"))

	fmt.Fprintf(out, "Importing %d products...\n", len(products))

	results := make([]importResult, len(products))
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup

	for i, p := range products {
		wg.Add(1)
		go func(idx int, product importProductInput) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			results[idx] = importProductResult(product, func(variables map[string]interface{}) (*gql.ProductSetResult, error) {
				return gql.ProductSet(shop, token, variables, options)
			})
		}(i, p)
	}

	wg.Wait()

	var failures int

	if jsonOutput {
		var jsonResults []importResult
		jsonResults, failures = buildImportJSONResults(results)

		b, err := json.MarshalIndent(jsonResults, "", "  ")
		if err != nil {
			return err
		}

		fmt.Println(string(b))
	} else {
		fmt.Fprintln(out, "Done!")

		t := tabby.New()
		t.AddHeader("Row", "Product", "Status")

		for _, r := range results {
			if r.Err != nil {
				failures++
				t.AddLine(r.Row, "", "Error: "+r.Err.Error())
			} else if len(r.Errors) > 0 {
				failures++
				t.AddLine(r.Row, r.ID, "Error: "+strings.Join(r.Errors, "; "))
			} else {
				t.AddLine(r.Row, r.ID, "OK")
			}
		}
		t.Print()
	}

	if failures > 0 {
		return cli.Exit("", 1)
	}

	return nil
}
