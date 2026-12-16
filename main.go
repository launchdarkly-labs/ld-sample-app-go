// ToggleWear Mini: a small storefront that shows how to use LaunchDarkly
// feature flags and targeting from Go (this file) and from JavaScript
// in the browser (static/js/app.js).
//
// What to look for in this file:
//   1. Connecting to LaunchDarkly      -> main()
//   2. Building a context              -> buildContext()
//   3. Evaluating a flag for a context -> getProducts()
//   4. Sending a custom event          -> addToCart()

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/joho/godotenv"
	"github.com/launchdarkly/go-sdk-common/v3/ldcontext"
	"github.com/launchdarkly/go-sdk-common/v3/ldvalue"
	ld "github.com/launchdarkly/go-server-sdk/v7"
)

// The port the site runs on.
const port = 3000

// ---------------------------------------------------------------------------
// Sample data
// ---------------------------------------------------------------------------

// Shopper is one of the people you can "shop as". Each one becomes a
// LaunchDarkly context. Role and Tier are the attributes the targeting
// rules look at.
type Shopper struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Role      string `json:"role"` // "shopper", "beta" or "developer"
	Tier      string `json:"tier"` // "none", "gold" or "platinum"
	Anonymous bool   `json:"anonymous"`
}

var shoppers = []Shopper{
	{Key: "guest", Name: "Guest", Role: "shopper", Tier: "none", Anonymous: true},
	{Key: "alex-rivera", Name: "Alex Rivera", Role: "shopper", Tier: "gold", Anonymous: false},
	{Key: "diane-whitaker", Name: "Diane Whitaker", Role: "shopper", Tier: "platinum", Anonymous: false},
	{Key: "megan-caldwell", Name: "Megan Caldwell", Role: "beta", Tier: "none", Anonymous: false},
	{Key: "chris-donovan", Name: "Chris Donovan", Role: "developer", Tier: "none", Anonymous: false},
}

// Product is something the store sells. It is also the shape of a product
// in the JSON that the browser gets.
type Product struct {
	Name        string `json:"name"`
	Price       int    `json:"price"`       // whole US dollars
	MemberPrice *int   `json:"memberPrice"` // null when there is no discount
	Image       string `json:"image"`
	EarlyAccess bool   `json:"earlyAccess"` // part of the "early access drop"
}

var products = []Product{
	{Name: "ToggleWear Hoodie", Price: 68, Image: "hoodie.webp", EarlyAccess: true},
	{Name: "ToggleWear Tee", Price: 34, Image: "tee.webp", EarlyAccess: true},
	{Name: "Bucket Hat", Price: 34, Image: "bucket-hat.webp", EarlyAccess: true},
	{Name: "Checkerboard Socks", Price: 18, Image: "socks.webp", EarlyAccess: true},
	{Name: "ToggleWear Cap", Price: 32, Image: "cap.webp", EarlyAccess: false},
	{Name: "Enamel Mug Set", Price: 28, Image: "mugs.webp", EarlyAccess: false},
	{Name: "Sticker Pack", Price: 12, Image: "stickers.webp", EarlyAccess: false},
	{Name: "Canvas Tote", Price: 24, Image: "tote.webp", EarlyAccess: false},
}

// ---------------------------------------------------------------------------
// LaunchDarkly
// ---------------------------------------------------------------------------

// The LaunchDarkly client. main() creates it once, and the routes share it.
var client *ld.LDClient

// buildContext makes the context for a shopper.
//
// A context tells LaunchDarkly who a flag is being evaluated for.
// Targeting rules match on its attributes (here: role and tier).
// The browser builds the same context in static/js/app.js.
func buildContext(shopper Shopper) ldcontext.Context {
	return ldcontext.NewBuilder(shopper.Key).
		Kind("user").
		Name(shopper.Name).
		Anonymous(shopper.Anonymous).
		SetString("role", shopper.Role).
		SetString("tier", shopper.Tier).
		Build()
}

// ---------------------------------------------------------------------------
// Routes
// ---------------------------------------------------------------------------

// GET /api/config
// Gives the browser what it needs to start the JavaScript SDK.
// The client-side ID is safe to share with browsers. The SDK key is not.
func getConfig(clientSideID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, map[string]any{
			"clientSideId": clientSideID,
			"shoppers":     shoppers,
		})
	}
}

// findShopper finds the shopper the browser asked for. Falls back to the
// guest.
func findShopper(r *http.Request) Shopper {
	for _, shopper := range shoppers {
		if shopper.Key == r.URL.Query().Get("shopper") {
			return shopper
		}
	}
	return shoppers[0]
}

// GET /api/products?shopper=alex-rivera
// Evaluates the memberPricing flag in Go for the chosen shopper.
func getProducts(w http.ResponseWriter, r *http.Request) {
	context := buildContext(findShopper(r))

	// Evaluate the flag. The last argument is the fallback value, used when
	// the flag does not exist or LaunchDarkly cannot be reached. In those
	// cases the SDK also returns an error. We do not need it here, because
	// the fallback value is all we want.
	//
	// BoolVariation() gives only the value. BoolVariationDetail() also
	// gives the reason for the value, such as which rule matched.
	memberPricing, detail, _ := client.BoolVariationDetail("memberPricing", context, false)

	pricedProducts := []Product{}
	for _, product := range products {
		if memberPricing {
			// Members get 15% off, rounded to the nearest dollar.
			memberPrice := int(math.Round(float64(product.Price) * 0.85))
			product.MemberPrice = &memberPrice
		}
		pricedProducts = append(pricedProducts, product)
	}

	sendJSON(w, map[string]any{
		"memberPricing":       memberPricing,
		"memberPricingReason": detail.Reason,
		"products":            pricedProducts,
	})
}

// POST /api/cart?shopper=alex-rivera&product=Bucket%20Hat
// Sends a custom event to LaunchDarkly. Metrics count these events, so
// you can measure what a flag change does to your shoppers.
func addToCart(w http.ResponseWriter, r *http.Request) {
	context := buildContext(findShopper(r))
	product := r.URL.Query().Get("product")

	// "add-to-cart" is the event key. A metric in LaunchDarkly listens for
	// this key. The data is optional and can be any JSON.
	client.TrackData("add-to-cart", context, ldvalue.ObjectBuild().SetString("product", product).Build())

	sendJSON(w, map[string]any{"event": "add-to-cart", "product": product})
}

// sendJSON writes a value to the browser as JSON.
func sendJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

// noCache tells browsers to check for a newer copy of a file every time,
// so your edits always show up.
func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------
// Start up
// ---------------------------------------------------------------------------

// readKey reads a key from the environment. If the key is missing, it
// prints a message and stops the app.
func readKey(name string) string {
	value, found := os.LookupEnv(name)
	if !found {
		fmt.Fprintln(os.Stderr, name+" is not set. Add it to the .env file, or set it as an environment variable.")
		os.Exit(1)
	}
	return value
}

func main() {
	// Read LD_SDK_KEY and LD_CLIENT_KEY from a .env file, if there is one.
	godotenv.Load()
	sdkKey := readKey("LD_SDK_KEY")
	clientSideID := readKey("LD_CLIENT_KEY")

	// Connect to LaunchDarkly. Create one client and share it for the life
	// of the app. It keeps a streaming connection open, so flag changes
	// arrive within moments and every evaluation uses the latest rules.
	//
	// This waits up to 5 seconds for the first set of flag data. If that
	// fails we still get a client, and it keeps trying in the background.
	var err error
	client, err = ld.MakeClient(sdkKey, 5*time.Second)
	if client == nil {
		fmt.Fprintln(os.Stderr, "Could not create the LaunchDarkly client:", err)
		os.Exit(1)
	}
	if err == nil {
		fmt.Println("LaunchDarkly SDK successfully initialized!")
	} else {
		fmt.Fprintln(os.Stderr, "LaunchDarkly SDK failed to initialize. Flags will use fallback values.")
	}

	// Note: the Go SDK can also tell you when a flag changes, with
	// client.GetFlagTracker().AddFlagChangeListener(). This app does not
	// need it: the client always holds the latest flag data, so each request
	// evaluates the current rules. The browser listens for changes instead
	// (see static/js/app.js).

	http.HandleFunc("GET /api/config", getConfig(clientSideID))
	http.HandleFunc("GET /api/products", getProducts)
	http.HandleFunc("POST /api/cart", addToCart)

	// Everything else is a plain file from the static folder.
	http.Handle("/", noCache(http.FileServer(http.Dir("static"))))

	// Start listening. This fails if another program is using the port.
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not start the server on port %d: %v\n", port, err)
		os.Exit(1)
	}

	fmt.Printf("ToggleWear Mini is running at http://localhost:%d\n", port)
	go http.Serve(listener, nil)

	// Wait here until you press Ctrl+C.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop

	// Send any analytics events that are still waiting, then disconnect.
	client.Close()
	fmt.Println("Service closed successfully")
}
