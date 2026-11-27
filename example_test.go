package columnarsqlengine_test

import (
	"context"
	"fmt"
	"log"
	"strings"

	columnarsqlengine "github.com/Trysac/u409-columnar-sql-engine"
)

// Example registers a CSV table and runs a filtered aggregate. The empty discount cell is NULL,
// so "discount > 5" is UNKNOWN for that row and the row is filtered out, as in standard SQL.
func Example() {
	eng := columnarsqlengine.New()
	defer eng.Close()

	csv := "region,amount,discount\nnorth,120,10\nsouth,80,\nnorth,45,2\nsouth,200,15\n"
	schema := []columnarsqlengine.DataType{
		columnarsqlengine.TypeVarChar,
		columnarsqlengine.TypeInt64,
		columnarsqlengine.TypeInt64,
	}
	if err := eng.RegisterCSV("sales", strings.NewReader(csv), schema); err != nil {
		log.Fatal(err)
	}

	rows, err := eng.Query(context.Background(),
		"SELECT region, SUM(amount) AS total FROM sales WHERE discount > 5 GROUP BY region ORDER BY region")
	if err != nil {
		log.Fatal(err)
	}
	defer rows.Close()

	for rows.Next() {
		var region string
		var total int64
		if err := rows.Scan(&region, &total); err != nil {
			log.Fatal(err)
		}
		fmt.Println(region, total)
	}

	nulls, err := eng.Query(context.Background(), "SELECT region FROM sales WHERE discount IS NULL")
	if err != nil {
		log.Fatal(err)
	}
	defer nulls.Close()
	for nulls.Next() {
		var region string
		if err := nulls.Scan(&region); err != nil {
			log.Fatal(err)
		}
		fmt.Println("no discount:", region)
	}
	// Output:
	// north 120
	// south 200
	// no discount: south
}
