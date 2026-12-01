package main

import (
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"os/signal"
	"strconv"
	"sync"

	"github.com/joho/godotenv"
	"github.com/mxschmitt/playwright-go"
)

// Quantity of billings i want to do
const billingQty = 40

const (
	unidades     = "7" // detalle_medida: Unidades
	kilogramos   = "1" // detalle_medida: Kilogramos
	iva21Percent = "5" // detalle_tipo_iva: 21%
)

// A product line of the invoice. Quantity and price are random values
// between min and max (both inclusive).
type product struct {
	text               string
	unitsMin, unitsMax int
	priceMin, priceMax int
	measurement        string
	ivaCondition       string
}

var products = []product{
	{text: "LACTEOS Y DERIVADOS", unitsMin: 36, unitsMax: 50, priceMin: 305, priceMax: 370, measurement: unidades, ivaCondition: iva21Percent},
	{text: "PASTAS FRESCAS", unitsMin: 10, unitsMax: 26, priceMin: 305, priceMax: 320, measurement: unidades, ivaCondition: iva21Percent},
	{text: "PANES", unitsMin: 5, unitsMax: 18, priceMin: 305, priceMax: 320, measurement: unidades, ivaCondition: iva21Percent},
	{text: "QUESOS Y EMBUTIDOS", unitsMin: 5, unitsMax: 7, priceMin: 1350, priceMax: 1600, measurement: kilogramos, ivaCondition: iva21Percent},
}

func randomBetween(min, max int) int {
	return rand.IntN(max-min+1) + min
}

func main() {
	// Load environment variables from .env file
	if err := godotenv.Load(); err != nil {
		log.Printf("could not load .env: %v", err)
	}
	for _, name := range []string{"AFIP_URL", "AFIP_CUIT", "AFIP_PASSWORD"} {
		if os.Getenv(name) == "" {
			log.Fatalf("missing environment variable %s (see .env.example)", name)
		}
	}

	// Downloads the Playwright driver and Chromium on the first run
	if err := playwright.Install(&playwright.RunOptions{Browsers: []string{"chromium"}, NoInstallShell: true}); err != nil {
		log.Fatalf("could not install playwright: %v", err)
	}
	pw, err := playwright.Run()
	if err != nil {
		log.Fatalf("could not start playwright: %v", err)
	}
	defer pw.Stop()

	browser, err := pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{
		Headless: playwright.Bool(false),
		Args:     []string{"--start-maximized"},
	})
	if err != nil {
		log.Fatalf("could not launch browser: %v", err)
	}
	defer browser.Close()

	// NoViewport makes the page use the whole maximized window
	page, err := browser.NewPage(playwright.BrowserNewPageOptions{NoViewport: playwright.Bool(true)})
	if err != nil {
		log.Fatalf("could not open page: %v", err)
	}

	pageClosed := make(chan struct{})
	var closeOnce sync.Once
	page.OnClose(func(playwright.Page) { closeOnce.Do(func() { close(pageClosed) }) })

	page.OnDialog(func(dialog playwright.Dialog) {
		if err := dialog.Accept(); err != nil {
			log.Printf("could not accept dialog: %v", err)
		}
	})

	// Whenever the "no volver a mostrar" popup shows up, Playwright clicks it
	// before running the next action
	err = page.AddLocatorHandler(page.Locator("#novolveramostrar"), func(popup playwright.Locator) {
		if err := popup.First().Click(); err != nil {
			log.Printf("could not dismiss popup: %v", err)
		}
	})
	if err != nil {
		log.Fatalf("could not register popup handler: %v", err)
	}

	if err := openWebPage(page); err != nil {
		log.Printf("automation stopped: %v", err)
	} else {
		log.Printf("finished generating %d invoices", billingQty)
	}

	// Keep the browser open, as the Node version did, until the window is
	// closed or Ctrl+C is pressed
	log.Print("close the browser window or press Ctrl+C to exit")
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	select {
	case <-pageClosed:
	case <-interrupt:
	}
}

func openWebPage(page playwright.Page) error {
	if _, err := page.Goto(os.Getenv("AFIP_URL")); err != nil {
		return err
	}
	if err := loginPage(page); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if err := mainPage(page); err != nil {
		return fmt.Errorf("company selection: %w", err)
	}

	for i := 1; i <= billingQty; i++ {
		if err := generateInvoice(page); err != nil {
			return fmt.Errorf("invoice %d/%d: %w", i, billingQty, err)
		}
	}
	return nil
}

func generateInvoice(page playwright.Page) error {
	steps := []func(playwright.Page) error{
		homePage,
		pointOfSalesPage,
		emissionDates,
		receptorInformationPage,
		billingPage,
		confirmBillingPage,
	}
	for _, step := range steps {
		if err := step(page); err != nil {
			return err
		}
	}
	return nil
}

func loginPage(page playwright.Page) error {
	// Type your CUIT and proceed
	if err := typeText(page, `#F1\:username`, os.Getenv("AFIP_CUIT")); err != nil {
		return err
	}
	if err := click(page, `#F1\:btnSiguiente`); err != nil {
		return err
	}

	// Type the password once its page loads and proceed
	if err := typeText(page, `#F1\:password`, os.Getenv("AFIP_PASSWORD")); err != nil {
		return err
	}
	return click(page, `#F1\:btnIngresar`)
}

func mainPage(page playwright.Page) error {
	return click(page, ".btn_empresa")
}

func homePage(page playwright.Page) error {
	// "Generar Comprobantes"
	return click(page, "#btn_gen_cmp")
}

func pointOfSalesPage(page playwright.Page) error {
	const billingAdress = "3"
	const facturaB = "19"

	if err := selectValue(page, "#puntodeventa", billingAdress); err != nil {
		return err
	}

	// The page fills this select ~350ms after choosing the point of sale.
	// SelectOption waits until the option exists, so no timeout is needed.
	if err := selectValue(page, "#universocomprobante", facturaB); err != nil {
		return err
	}
	return click(page, `input[value="Continuar >"][onclick="validarCampos();"]`)
}

func emissionDates(page playwright.Page) error {
	// The emission date is left at its default (today)
	const producto = "1"      // Producto
	const perMinor = "472111" // Venta al por menor

	// Concept of sale
	if err := selectValue(page, "select#idconcepto", producto); err != nil {
		return err
	}
	// Type of sale
	if err := selectValue(page, "select#actiAsociadaId", perMinor); err != nil {
		return err
	}
	return click(page, `input[value="Continuar >"]`)
}

func receptorInformationPage(page playwright.Page) error {
	const consumidorFinal = "5"

	if err := selectValue(page, "select#idivareceptor", consumidorFinal); err != nil {
		return err
	}
	// Contado
	if err := click(page, "input#formadepago1"); err != nil {
		return err
	}
	return click(page, `input[value="Continuar >"]`)
}

func billingPage(page playwright.Page) error {
	const addButtonSelector = `input[value="Agregar línea descripción"]`

	for i, p := range products {
		row := i + 1

		// Product or service
		if err := typeText(page, fmt.Sprintf("#detalle_descripcion%d", row), p.text); err != nil {
			return err
		}

		// Quantity
		quantityInput := fmt.Sprintf("#detalle_cantidad%d", row)
		if err := page.Locator(quantityInput).First().Clear(); err != nil {
			return err
		}
		quantity := randomBetween(p.unitsMin, p.unitsMax)
		if err := typeText(page, quantityInput, strconv.Itoa(quantity)); err != nil {
			return err
		}

		// Measurement
		if err := selectValue(page, fmt.Sprintf("#detalle_medida%d", row), p.measurement); err != nil {
			return err
		}

		// Price
		price := randomBetween(p.priceMin, p.priceMax)
		if err := typeText(page, fmt.Sprintf("#detalle_precio%d", row), strconv.Itoa(price)); err != nil {
			return err
		}

		// IVA Percentage
		if err := selectValue(page, fmt.Sprintf("#detalle_tipo_iva%d", row), p.ivaCondition); err != nil {
			return err
		}

		if row < len(products) {
			if err := click(page, addButtonSelector); err != nil {
				return err
			}
		}
	}

	total, err := page.Evaluate(`() => document.querySelector("#imptotal")?.value ?? null`)
	if err != nil {
		return err
	}
	// Only the total goes to stdout, one per line, so the list is easy to copy
	fmt.Println(total)

	return click(page, `input[value="Continuar >"]`)
}

func confirmBillingPage(page playwright.Page) error {
	// Confirm billing
	if err := click(page, "#btngenerar"); err != nil {
		return err
	}

	// AFIP asks again in a modal dialog. Exact matching keeps it from
	// matching the "Confirmar Datos..." button behind the dialog.
	confirmar := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{
		Name:  "Confirmar",
		Exact: playwright.Bool(true),
	}).First()
	if err := confirmar.Click(playwright.LocatorClickOptions{Timeout: playwright.Float(5000)}); err != nil {
		log.Printf("could not click Confirmar button: %v", err)
	}

	// Return to home
	return click(page, `input[value="Menú Principal"]`)
}

// The helpers below act on the first match, like Puppeteer did, so a page
// with a repeated selector doesn't fail Playwright's strict mode.

func click(page playwright.Page, selector string) error {
	return page.Locator(selector).First().Click()
}

// typeText presses each key like Puppeteer's page.type, so the page's
// keyboard handlers (e.g. the ones updating totals) still run.
func typeText(page playwright.Page, selector, text string) error {
	return page.Locator(selector).First().PressSequentially(text)
}

func selectValue(page playwright.Page, selector, value string) error {
	_, err := page.Locator(selector).First().SelectOption(playwright.SelectOptionValues{
		Values: &[]string{value},
	})
	return err
}
