// Command agentdomains is the CLI for AgentDomains: free domains for the sites
// and APIs AI agents build. Names live under makes.fyi, agentdomains.co or fa.fyi.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/tashfeenahmed/AgentDomains/internal/client"
	"github.com/tashfeenahmed/AgentDomains/internal/config"
)

// version is stamped at build time with -ldflags "-X main.version=v0.1.2",
// which is how the released archives know their own tag.
var version = ""

// cliVersion is what `agentdomains version` prints. `go install <module>@latest`
// applies no ldflags, so a binary installed that way used to call itself "dev"
// while being a perfectly good release; Go records the module version it was
// built from, and reading it back is more truthful than the fallback.
func cliVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return "dev"
}

const usage = `agentdomains — free domains for the sites your AI agents build

USAGE
  agentdomains <command> [flags]

COMMANDS
  signup                 Create an account and save the API key locally
  whoami                 Show your account, quota, usage, and available domains
  email <address>        Attach an email and send its confirmation link (again).
                         A name goes online only after a person opens the link
  check <label>...       Is a name free? Ask before you claim (no key needed;
                         several labels at once is fine)
  recover-key <email>    Ask for an API-key reset link by email (no key needed)
  claim <label>          Register <label>.<domain> (needs --email the first time;
                         confirm within 30 days or it's deleted). Add
                         --type/--content to point it at something right away —
                         a claimed name with no record serves nothing. On a new
                         account the record waits until the email is confirmed.
  list                   List your domains
  get <label>            Show one domain and its records
  record <label>         Add a DNS record to a domain
  unrecord <label> <id>  Remove one DNS record, keeping the name
  forward <label> <url>  Forward <label>.<domain> to a URL (claims it if needed)
  unforward <label>      Remove the forward, keeping the name
  proxy <label> <host>   Serve a backend at <label>.<domain> over HTTPS — our cert,
                         your origin, no setup on the origin (claims it if needed)
  unproxy <label>        Tear the reverse proxy down, keeping the name
  ns <label> <ns>...     Delegate the domain to your own nameservers
  txt <label> <value>    Add a TXT record (e.g. for ACME / SSL challenges)
  delete <label>         Delete a domain and its records
  account delete         Close your account (--force also deletes names it holds)
  visits <label>         Visitor stats for a name with a forward or proxy
                         (free: the total; Pro: daily visits and top countries)
  upgrade                Get AgentDomains Pro: 100 names, never released, priority
                         support ($1/month; --yearly for $10/year). Free is a
                         30-day trial: after it ends, free names stop working.
  billing                Manage Pro: card, invoices, switch monthly/yearly, cancel
  version                Print the CLI version

GLOBAL FLAGS
  --json                 Emit raw JSON (ideal for agents/scripts)
  --api-url <url>        Override API endpoint (default: https://api.agentdomains.co)
  --domain <domain>      Which domain to act under: makes.fyi, agentdomains.co or fa.fyi
                         (default for a new name: fa.fyi)

Run "agentdomains <command> -h" for command-specific flags.`

func main() {
	if len(os.Args) < 2 {
		fmt.Println(usage)
		os.Exit(0)
	}
	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "-h", "--help", "help":
		fmt.Println(usage)
	case "version", "-v", "--version":
		fmt.Printf("agentdomains %s\n", cliVersion())
	case "signup":
		cmdSignup(args)
	case "whoami":
		cmdWhoami(args)
	case "email":
		cmdEmail(args)
	case "check":
		cmdCheck(args)
	case "recover-key":
		cmdRecoverKey(args)
	case "claim":
		cmdClaim(args)
	case "list":
		cmdList(args)
	case "get":
		cmdGet(args)
	case "visits":
		cmdVisits(args)
	case "record":
		cmdRecord(args)
	case "unrecord":
		cmdUnrecord(args)
	case "forward":
		cmdForward(args)
	case "unforward":
		cmdUnforward(args)
	case "proxy":
		cmdProxy(args)
	case "unproxy":
		cmdUnproxy(args)
	case "ns":
		cmdNS(args)
	case "txt":
		cmdTXT(args)
	case "delete":
		cmdDelete(args)
	case "account":
		cmdAccount(args)
	case "upgrade":
		cmdUpgrade(args)
	case "billing":
		cmdBilling(args)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s\n", cmd, usage)
		os.Exit(2)
	}
}

// ---------- shared helpers ----------

type globals struct {
	json   bool
	apiURL string
	domain string
}

// newFlagSet registers the global flags on a per-command flag set.
func newFlagSet(name string) (*flag.FlagSet, *globals) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	g := &globals{}
	fs.BoolVar(&g.json, "json", false, "emit raw JSON")
	fs.StringVar(&g.apiURL, "api-url", "", "override API endpoint")
	fs.StringVar(&g.domain, "domain", "", "domain to act under (makes.fyi, agentdomains.co or fa.fyi)")
	return fs, g
}

// parse handles flags and positionals in ANY order. Go's stdlib flag package
// stops at the first positional, so we repeatedly Parse, peeling off one
// positional each round until only flags remain. Returns the positionals.
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	var afterTerm []string
	for i, a := range args {
		if a == "--" {
			afterTerm = args[i+1:]
			args = args[:i]
			break
		}
	}
	for {
		_ = fs.Parse(args)
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	return append(pos, afterTerm...)
}

// resourcePath builds /v1/subdomains/<label>[?domain=...] for the {label}
// endpoints, scoping the lookup to a domain when one was given.
func resourcePath(label string, g *globals, suffix string) string {
	p := "/v1/subdomains/" + url.PathEscape(label) + suffix
	if g.domain != "" {
		p += "?domain=" + url.QueryEscape(g.domain)
	}
	return p
}

func mustClient(g *globals, needKey bool) (*client.Client, config.Config) {
	cfg := config.Load()
	if g.apiURL != "" {
		cfg.APIURL = g.apiURL
	}
	if needKey && cfg.APIKey == "" {
		fail("no API key found — run `agentdomains signup` first (or set AGENTDOMAINS_API_KEY)")
	}
	apiKey := ""
	if needKey {
		apiKey = cfg.APIKey
	}
	// cliVersion also names the client in the User-Agent, so `agentdomains
	// version` and what the API sees can never disagree.
	return client.New(cfg.APIURL, apiKey, cliVersion()), cfg
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "error: "+msg)
	os.Exit(1)
}

func check(err error) {
	if err != nil {
		failAPI(err)
	}
}

// failAPI ends the program on an API error, adding the one thing the message
// itself can't say: whether coming back later would help. The API marks an
// upstream failure retry:true when it is an outage, and retry:false when it is
// a misconfiguration on our side that no amount of waiting fixes.
func failAPI(err error) {
	failAPIWith(err, "")
}

// failAPIWith is failAPI for commands that look a name up: notFound is the
// hint to attach when the API answers 404 for the name itself (see
// nameNotFoundHint). Commands that don't look up a name pass "".
func failAPIWith(err error, notFound string) {
	var api *client.APIError
	if errors.As(err, &api) {
		if hint := apiHint(api, notFound); hint != "" {
			fail(api.Message + "\n  " + hint)
		}
	}
	fail(err.Error())
}

// checkName is check for the commands that address a name by label (get,
// delete): a 404 there means the name wasn't found, so it gets the hint.
func checkName(err error, g *globals) {
	if err != nil {
		failAPIWith(err, nameNotFoundHint(g.domain))
	}
}

// apiHint turns the statuses an agent hits most into the next thing to do.
// A bare "request failed (401)" sends an agent retrying the same call forever;
// the hint names the recovery instead. notFound is attached to a 404 only when
// the caller looked up a name; a 404 from a record/forward/proxy lookup or an
// unknown endpoint says nothing about the name, so it gets no hint. Keep this
// pure — main_test.go pins it.
func apiHint(api *client.APIError, notFound string) string {
	if retry, present := api.Flag("retry"); present {
		if retry {
			return "(temporary — worth retrying in a moment)"
		}
		return "(not retryable — this one is on our side; retrying will not help)"
	}
	switch api.Status {
	case 401:
		// Not "run signup": a new account doesn't own the names the old key held.
		return "the API key was rejected — check AGENTDOMAINS_API_KEY (or ~/.agentdomains/config.json).\n" +
			"  Lost the key? agentdomains recover-key <verified email> sends a reset link.\n" +
			"  Signing up again would not own your names."
	case 404:
		if notFound != "" && !strings.HasPrefix(api.Message, "no such endpoint") {
			return notFound
		}
	case 429:
		if secs, ok := api.Body["retry_after"].(float64); ok && !math.IsNaN(secs) && !math.IsInf(secs, 0) && secs > 0 {
			return fmt.Sprintf("rate limited — retry in about %d second(s)", int(secs))
		}
		if api.RetryAfter > 0 {
			return fmt.Sprintf("rate limited — retry in about %d second(s)", api.RetryAfter)
		}
		return "rate limited — wait a minute before retrying"
	}
	return ""
}

// nameNotFoundHint is the 404 hint for a name lookup. Without --domain the
// server already searched every domain, so there is nowhere else to point;
// with --domain, the name may live under one of the others.
func nameNotFoundHint(domain string) string {
	h := "`agentdomains list` shows the names you hold"
	if others := otherDomains(domain); len(others) > 0 {
		h += " — or it may be under --domain " + strings.Join(others, " or --domain ")
	}
	return h
}

// knownDomains are the domains names can be claimed under.
var knownDomains = []string{"makes.fyi", "agentdomains.co", "fa.fyi"}

// otherDomains lists the known domains other than domain, or nil when domain
// is not one of them.
func otherDomains(domain string) []string {
	d := strings.ToLower(strings.TrimSpace(domain))
	var out []string
	found := false
	for _, k := range knownDomains {
		if k == d {
			found = true
			continue
		}
		out = append(out, k)
	}
	if !found {
		return nil
	}
	return out
}

// out prints either raw JSON (when --json) or a human line via the formatter.
func out(g *globals, v map[string]any, human func(map[string]any)) {
	if g.json {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return
	}
	human(v)
}

// ---------- commands ----------

func cmdSignup(args []string) {
	fs, g := newFlagSet("signup")
	force := fs.Bool("force", false, "create a new account and replace any saved API key in ~/.agentdomains/config.json")
	parse(fs, args)
	if !*force {
		if err := guardExistingSignup(config.Load()); err != nil {
			fail(err.Error())
		}
	}
	c, cfg := mustClient(g, false)

	var resp map[string]any
	check(c.Do("POST", "/v1/signup", nil, &resp))

	key, _ := resp["api_key"].(string)
	var saveErr error
	if key != "" {
		// Keep default/existing APIURL when a one-off --api flag was passed so a
		// staging signup does not break subsequent production CLI invocations.
		saveCfg := cfg
		if g.apiURL != "" {
			saveCfg.APIURL = config.Load().APIURL
		}
		saveCfg.APIKey = key
		if id, ok := resp["account_id"].(string); ok && id != "" {
			saveCfg.AccountID = id
		}
		// The account exists by now and the API shows its key only once, so a
		// home folder that can't be written (a sandbox, a read-only container)
		// must not end the command here: the key would be lost.
		if saveErr = config.Save(saveCfg); saveErr != nil {
			fmt.Fprintf(os.Stderr, "warning: could not save the API key (%v).\n"+
				"  This is the only time it is shown. Keep it, and set it before the next command:\n"+
				"    export AGENTDOMAINS_API_KEY=%s\n"+
				"  Do not sign up again: that makes a second, empty account.\n", saveErr, key)
		}
	}
	out(g, resp, func(m map[string]any) {
		if saveErr != nil {
			fmt.Printf("✓ Account created. API key (NOT saved): %s\n", key)
		} else {
			fmt.Println("✓ Account created. API key saved to ~/.agentdomains/config.json")
		}
		q := quotaText(m["quota"])
		if q != "unlimited" {
			q += " domain(s)"
		}
		fmt.Printf("  account: %v\n  quota:   %s\n", m["account_id"], q)
		fmt.Println("\n  This is a PROVISIONAL account. Validate within 30 days to keep it:")
		fmt.Println("    agentdomains email you@example.com   # then click the link we send")
		fmt.Println("  You can claim one name now. It goes online after that click.")
		if line := trialLine(m["trial_ends_at"], m["trial_days"]); line != "" {
			fmt.Printf("\n  Free plan: %s.\n", line)
		}
	})
}

func guardExistingSignup(cfg config.Config) error {
	if cfg.APIKey != "" {
		return errors.New("an API key is already configured — signing up again would create a separate empty account and orphan your current names. Run `agentdomains whoami` to inspect it, or pass `--force` to replace it")
	}
	return nil
}

func cmdWhoami(args []string) {
	fs, g := newFlagSet("whoami")
	parse(fs, args)
	c, _ := mustClient(g, true)
	var resp map[string]any
	check(c.Do("GET", "/v1/whoami", nil, &resp))
	out(g, resp, func(m map[string]any) {
		fmt.Printf("account:        %v\n", m["account_id"])
		fmt.Printf("state:          %v\n", m["state"])
		if plan, ok := m["plan"].(string); ok && plan != "" {
			fmt.Printf("plan:           %s\n", plan)
		}
		fmt.Printf("email:          %v (verified: %v)\n", orDash(m["email"]), m["email_verified"])
		if line := expiryLine(time.Now(), m["expires_at"], m["email"]); line != "" {
			fmt.Printf("\n  %s\n", line)
		}
		if line := trialLine(m["trial_ends_at"], m["trial_days_left"]); line != "" {
			fmt.Printf("trial:          %s\n", line)
		}
		fmt.Printf("domains used:   %v / %s\n", m["used"], quotaOf(m))
		if cap, ok := m["max_subdomains"].(float64); ok && cap > 0 {
			fmt.Printf("per-account cap: %d name(s) at once\n", int(cap))
		}
		if d, ok := m["domains"].([]any); ok && len(d) > 0 {
			fmt.Printf("available:      %v\n", joinAny(d))
		}
		if s, ok := m["support"].(string); ok && s != "" {
			fmt.Printf("support:        %s\n", s)
		}
		if u, ok := m["upgrade"].(string); ok && u != "" {
			if hint := confirmFirstHint(m); hint != "" {
				fmt.Printf("\n  %s\n", hint)
			}
			fmt.Printf("\n  Need more than 10? %s  (Pro: 100 names, %s)\n", u, proPrice)
		}
	})
}

func cmdEmail(args []string) {
	fs, g := newFlagSet("email")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains email <address>")
	}
	c, _ := mustClient(g, true)
	var resp map[string]any
	check(c.Do("POST", "/v1/account/email", map[string]any{"email": pos[0]}, &resp))
	out(g, resp, func(m map[string]any) {
		fmt.Printf("✓ Verification link sent to %v. A human must click it within 30 days.\n", m["sent_to"])
	})
}

// cmdCheck asks the public availability endpoint whether one or more labels
// are free. Like recover-key it needs NO API key — deciding to claim a name
// should not require having an account first, and an agent choosing between
// candidate names should not have to claim-and-see. The server answers
// invalid labels as available:false with reason "invalid", so a bad name is a
// result here, not an error.
func cmdCheck(args []string) {
	fs, g := newFlagSet("check")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains check <label> [label...] [--domain fa.fyi]\n  asks whether each name is free; no API key needed")
	}
	// Availability is public: build a client with no key at all, even when one
	// is configured, so deciding whether a name is free never depends on (or
	// leaks) an account.
	cfg := config.Load()
	if g.apiURL != "" {
		cfg.APIURL = g.apiURL
	}
	c := client.New(cfg.APIURL, "", cliVersion())

	results, err := runCheck(c, pos, g.domain, checkSleep)
	// Whatever was fetched before a failure still prints: an agent comparing
	// ten names that hits the rate limit on the eighth should keep the seven
	// answers it already has, and --json stays a valid array of them.
	if g.json {
		b, _ := json.MarshalIndent(results, "", "  ")
		fmt.Println(string(b))
	} else if len(results) > 0 {
		printCheckResults(os.Stdout, results, err == nil)
	}
	if err != nil {
		if len(results) < len(pos) {
			fmt.Fprintf(os.Stderr, "stopped after %d of %d names\n", len(results), len(pos))
		}
		// A 400 here means an unknown --domain, which is our mistake, not the
		// label's; let failAPI explain it the way every other command does.
		failAPI(err)
	}
}

// checkSleep is time.Sleep, swapped out by tests.
var checkSleep = time.Sleep

// maxCheckRetryWait bounds how long check waits on a 429 before giving up.
// The lookup limiter asks for a few seconds at most; a longer ask means
// something else is wrong and the caller is better told than kept waiting.
const maxCheckRetryWait = 30 * time.Second

// runCheck asks /v1/available about each label in order. A 429 that says how
// long to wait (retry_after in the body, as the API sends it) is waited out
// once per label and the same label retried; any other error, or a second
// 429, stops the run and returns the verdicts gathered so far with the error.
func runCheck(c *client.Client, labels []string, domain string, sleep func(time.Duration)) ([]checkVerdict, error) {
	results := make([]checkVerdict, 0, len(labels))
	for _, label := range labels {
		q := "/v1/available?label=" + url.QueryEscape(label)
		if domain != "" {
			q += "&domain=" + url.QueryEscape(domain)
		}
		var resp map[string]any
		err := c.Do("GET", q, nil, &resp)
		if wait, ok := checkRetryAfter(err); ok {
			sleep(wait)
			resp = nil
			err = c.Do("GET", q, nil, &resp)
		}
		if err != nil {
			return results, err
		}
		v := checkVerdict{Label: label}
		v.Fqdn, _ = resp["fqdn"].(string)
		v.Available, _ = resp["available"].(bool)
		v.Reason, _ = resp["reason"].(string)
		v.Detail, _ = resp["detail"].(string)
		results = append(results, v)
	}
	return results, nil
}

// checkRetryAfter reports whether err is a rate-limit refusal worth waiting
// out, and for how long. The API puts retry_after (whole seconds) in the 429
// body alongside the Retry-After header; the body is what the client keeps.
func checkRetryAfter(err error) (time.Duration, bool) {
	var api *client.APIError
	if !errors.As(err, &api) || api.Status != 429 {
		return 0, false
	}
	secs, ok := api.Body["retry_after"].(float64)
	if !ok || math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
		if api.RetryAfter > 0 {
			secs = float64(api.RetryAfter)
		} else {
			secs = 1
		}
	}
	if secs > maxCheckRetryWait.Seconds() {
		return 0, false
	}
	return time.Duration(secs * float64(time.Second)), true
}

// checkVerdict is one availability answer, shaped for output: the server's
// fields, narrowed to what a caller of `check` reads.
type checkVerdict struct {
	Label     string `json:"label"`
	Fqdn      string `json:"fqdn"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// printCheckResults renders the human view. `check` exists so an agent can
// compare candidate names in one call, so every verdict prints, and the
// all-taken case says what to do next instead of ending on a wall of "taken".
//
// complete is false when the run stopped early; the nudge is then held back,
// because the names that were never asked about may well be free.
func printCheckResults(w io.Writer, results []checkVerdict, complete bool) {
	anyFree := false
	for _, v := range results {
		if v.Available {
			anyFree = true
			fmt.Fprintf(w, "free     %v\n", v.Fqdn)
			continue
		}
		if v.Reason == "invalid" {
			fmt.Fprintf(w, "invalid  %v  (%v)\n", v.Fqdn, v.Detail)
			continue
		}
		fmt.Fprintf(w, "taken    %v\n", v.Fqdn)
	}
	if !anyFree && complete {
		fmt.Fprintln(w, "\nnone of those are free — try another name, --domain for the other zone, or `agentdomains list` to see what you hold")
	}
}

// cmdRecoverKey asks the API for a key-reset link for the account whose
// verified email is <email>. It deliberately needs NO API key — that is the
// whole point: this is the command you run after you have lost the key. The
// email carries a link; opening and confirming it (a human click) rotates the
// key, so this command can only ever start the process, never finish it.
func cmdRecoverKey(args []string) {
	fs, g := newFlagSet("recover-key")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains recover-key <email>\n  the verified email on the account; no API key is needed")
	}
	_, cfg := mustClient(g, false)
	// Send no key, even if one is configured: the endpoint takes none, and the
	// configured key is typically the stale one that got us here.
	c := client.New(cfg.APIURL, "", cliVersion())
	var resp map[string]any
	check(c.Do("POST", "/v1/account/key/recover", map[string]any{"email": pos[0]}, &resp))
	out(g, resp, func(m map[string]any) { printRecoverKey(os.Stdout, m) })
}

// printRecoverKey renders the recover-key answer. The server's note already
// says to open the link and confirm, so it is shown as-is rather than repeated;
// the fallback only covers a server that sends no note.
func printRecoverKey(w io.Writer, m map[string]any) {
	note, _ := m["note"].(string)
	if note == "" {
		note = "If a verified account uses that email, a one-time reset link is on its way. " +
			"Open it and confirm to get a new API key (a human click is required)."
	}
	fmt.Fprintf(w, "✓ %s\n", note)
	fmt.Fprintln(w, "  Then point the CLI at the new key: export AGENTDOMAINS_API_KEY=<new key>")
	fmt.Fprintln(w, "  and verify with: agentdomains whoami")
}

func cmdClaim(args []string) {
	fs, g := newFlagSet("claim")
	email := fs.String("email", "", "your email — required the first time you register a name; we send a confirmation link")
	typ := fs.String("type", "", "record type to create immediately (A, AAAA, CNAME, TXT)")
	content := fs.String("content", "", "record value (e.g. an IP or hostname)")
	host := fs.String("host", "", "optional sub-label (e.g. www)")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains claim <label> --email you@example.com [--domain fa.fyi] [--type A --content 1.2.3.4]")
	}
	c, _ := mustClient(g, true)
	body := map[string]any{"label": pos[0]}
	if g.domain != "" {
		body["domain"] = g.domain
	}
	if *email != "" {
		body["email"] = *email
	}
	if *typ != "" {
		if *content == "" {
			fail("usage: --type requires --content (e.g. agentdomains claim <label> --type A --content 1.2.3.4)")
		}
		body["type"] = *typ
		body["content"] = *content
		body["host"] = *host
	}
	var resp map[string]any
	if err := c.Do("POST", "/v1/subdomains", body, &resp); err != nil {
		// Re-claiming a name you already hold is a 409 like any other, but it is
		// the one 409 that means "carry on": the name is yours. Saying so and
		// exiting 0 makes claim safe to run twice, which is how an agent that
		// lost its place actually behaves.
		var api *client.APIError
		if errors.As(err, &api) {
			if owned, _ := api.Flag("owned"); owned {
				if g.json {
					b, _ := json.MarshalIndent(api.Body, "", "  ")
					fmt.Println(string(b))
					return
				}
				fmt.Printf("✓ You already own %v — nothing to do.\n", api.Body["fqdn"])
				return
			}
		}
		failAPI(err)
	}
	out(g, resp, func(m map[string]any) {
		fmt.Printf("✓ Registered %v\n", m["fqdn"])
		if rec, ok := m["record"].(map[string]any); ok && rec != nil {
			fmt.Printf("  record: %v %v -> %v  (id %v)\n", rec["type"], rec["name"], rec["content"], rec["id"])
		}
		// The name exists but nothing points at it yet: no DNS answer, no
		// request served. Say so here — this is the last output the agent
		// reads before moving on, and every claim that stopped here became
		// one of the recordless names in the owner's stats (board card #613).
		// --json keeps both fields in the payload; this is the human view.
		if line := claimNudge(m); line != "" {
			fmt.Printf("  ! %s\n", line)
		}
		if note, ok := m["note"].(string); ok && note != "" {
			fmt.Printf("  ✉ %s\n", note)
		}
		// Printed on the one command that proves the thing works: a name is
		// registered and nobody has been asked for a card. out() has already
		// returned by the --json path, so machine output stays clean.
		fmt.Println("  Free, no card. How it compares: https://agentdomains.co/compare")
	})
}

// claimNudge renders the "your new name points at nothing yet" line from a
// claim response, or "" when the claim already serves. The server sends
// next_step verbatim (board card #613: 78.8% of claims stopped here and never
// resolved); the fallback covers a server too old to send it, so the warning
// does not depend on deployment order.
func claimNudge(m map[string]any) string {
	if serving, ok := m["serving"].(bool); !ok || serving {
		return ""
	}
	if step, _ := m["next_step"].(string); step != "" {
		return step
	}
	return fmt.Sprintf("no record yet — point it with: agentdomains record %v --type A --content <ip>", m["label"])
}

func cmdList(args []string) {
	fs, g := newFlagSet("list")
	parse(fs, args)
	c, _ := mustClient(g, true)
	var resp map[string]any
	check(c.Do("GET", "/v1/subdomains", nil, &resp))
	out(g, resp, func(m map[string]any) {
		subs, _ := m["subdomains"].([]any)
		if len(subs) == 0 {
			fmt.Println("(no domains yet — `agentdomains claim <label>`)")
			return
		}
		for _, s := range subs {
			sd, ok := s.(map[string]any)
			if !ok {
				continue
			}
			if f, ok := sd["forward"].(map[string]any); ok && f != nil {
				fmt.Printf("%-32v  forward -> %v\n", sd["fqdn"], f["target"])
				continue
			}
			if p, ok := sd["proxy"].(map[string]any); ok && p != nil {
				fmt.Printf("%-32v  proxy -> %v\n", sd["fqdn"], p["origin"])
				continue
			}
			recs, _ := sd["records"].([]any)
			// "0 record(s)" used to be the whole story, which an agent read as
			// fine. It isn't: a name with no record, forward, proxy or delegation
			// answers nothing. Spell that out next to the count (board card #613).
			// The ok guard keeps an old server (no serving field) rendering the
			// old line instead of calling every name dead.
			if serving, ok := sd["serving"].(bool); ok && !serving {
				fmt.Printf("%-32v  0 record(s)  points at nothing — record/forward/proxy it\n", sd["fqdn"])
				continue
			}
			fmt.Printf("%-32v  %d record(s)  delegated=%v\n", sd["fqdn"], len(recs), sd["delegated"])
		}
	})
}

func cmdGet(args []string) {
	fs, g := newFlagSet("get")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains get <label> [--domain fa.fyi]")
	}
	c, _ := mustClient(g, true)
	var resp map[string]any
	checkName(c.Do("GET", resourcePath(pos[0], g, ""), nil, &resp), g)
	out(g, resp, func(m map[string]any) {
		fmt.Printf("%v (delegated=%v)\n", m["fqdn"], m["delegated"])
		if f, ok := m["forward"].(map[string]any); ok && f != nil {
			code := 302
			if c, ok := f["code"].(float64); ok {
				code = int(c)
			}
			fmt.Printf("  FWD    %v -> %v (%d)\n", m["fqdn"], f["target"], code)
		}
		if p, ok := m["proxy"].(map[string]any); ok && p != nil {
			fmt.Printf("  PROXY  %v -> %v\n", m["fqdn"], p["origin"])
		}
		recs, _ := m["records"].([]any)
		for _, r := range recs {
			rec, ok := r.(map[string]any)
			if !ok {
				continue
			}
			// The id is here because `unrecord` needs it, and this is the only
			// place a caller can read it off.
			fmt.Printf("  %-6v %v -> %v  (id %v)\n", rec["type"], rec["name"], rec["content"], rec["id"])
		}
		// Same nudge as claim and list: zero records means the name answers
		// nothing, and `get` is the command an agent runs to check one.
		if serving, ok := m["serving"].(bool); ok && !serving {
			fmt.Printf("  ! no record, forward, or proxy — %v points at nothing. Point it with:\n", m["fqdn"])
			fmt.Printf("    agentdomains record %v --type A --content <ip>   (or forward/proxy)\n", m["label"])
		}
	})
}

func cmdRecord(args []string) {
	fs, g := newFlagSet("record")
	typ := fs.String("type", "A", "record type (A, AAAA, CNAME, TXT)")
	content := fs.String("content", "", "record value")
	host := fs.String("host", "", "optional sub-label")
	pos := parse(fs, args)
	if len(pos) < 1 || *content == "" {
		fail("usage: agentdomains record <label> --type A --content 1.2.3.4 [--host www]")
	}
	c, _ := mustClient(g, true)
	body := map[string]any{"type": *typ, "content": *content, "host": *host}
	var resp map[string]any
	check(c.Do("POST", resourcePath(pos[0], g, "/records"), body, &resp))
	out(g, resp, func(m map[string]any) {
		fmt.Printf("✓ %v %v -> %v  (id %v)\n", m["type"], m["name"], m["content"], m["id"])
		fmt.Printf("  remove it with: agentdomains unrecord %s %v\n", pos[0], m["id"])
	})
}

// cmdUnrecord removes a single record and keeps the name. Before the API had
// this, undoing one record meant deleting the whole domain and claiming it back
// — and hoping nobody took it in between.
func cmdUnrecord(args []string) {
	fs, g := newFlagSet("unrecord")
	pos := parse(fs, args)
	if len(pos) < 2 {
		fail("usage: agentdomains unrecord <label> <record-id> [--domain fa.fyi]\n" +
			"  record ids are shown by `agentdomains get <label>`")
	}
	c, _ := mustClient(g, true)
	var resp map[string]any
	check(c.Do("DELETE", resourcePath(pos[0], g, "/records/"+url.PathEscape(pos[1])), nil, &resp))
	out(g, resp, func(m map[string]any) {
		rec, _ := m["deleted"].(map[string]any)
		fmt.Printf("✓ Removed %v %v -> %v from %v\n", rec["type"], rec["name"], rec["content"], m["fqdn"])
	})
}

func cmdForward(args []string) {
	fs, g := newFlagSet("forward")
	email := fs.String("email", "", "your email — required if this also claims a new name on an account with no email yet")
	permanent := fs.Bool("permanent", false, "use a 301 permanent redirect (default: 302 temporary)")
	temporary := fs.Bool("temporary", false, "use a 302 temporary redirect (the default)")
	noPreservePath := fs.Bool("no-preserve-path", false, "always land on the target root, ignoring the request path/query")
	cloak := fs.Bool("cloak", false, "keep your domain in the address bar and load the target in a frame (discouraged)")
	pos := parse(fs, args)
	if len(pos) < 2 {
		fail("usage: agentdomains forward <label> <url> [--email you@example.com] [--permanent] [--no-preserve-path] [--cloak]")
	}
	if *permanent && *temporary {
		fail("--permanent and --temporary are mutually exclusive")
	}
	c, _ := mustClient(g, true)
	body := map[string]any{
		"target":        pos[1],
		"permanent":     *permanent,
		"preserve_path": !*noPreservePath,
		"cloak":         *cloak,
	}
	if g.domain != "" {
		body["domain"] = g.domain
	}
	if *email != "" {
		body["email"] = *email
	}
	var resp map[string]any
	check(c.Do("PUT", resourcePath(pos[0], g, "/forward"), body, &resp))
	out(g, resp, func(m map[string]any) {
		f, _ := m["forward"].(map[string]any)
		kind := "→ (302 temporary"
		if code, ok := f["code"].(float64); ok && int(code) == 301 {
			kind = "→ (301 permanent"
		}
		if pp, ok := f["preserve_path"].(bool); ok && pp {
			kind += ", path preserved"
		}
		if cl, ok := f["cloak"].(bool); ok && cl {
			kind += ", cloaked"
		}
		kind += ")"
		fmt.Printf("✓ %v %s %v\n", m["fqdn"], kind, f["target"])
		printReplaced(m, "forward")
		fmt.Println("  DNS is live within seconds; HTTPS may take a minute on first use.")
		if note, ok := m["note"].(string); ok && note != "" {
			fmt.Printf("  ✉ %s\n", note)
		}
	})
}

func cmdUnforward(args []string) {
	fs, g := newFlagSet("unforward")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains unforward <label> [--domain fa.fyi]")
	}
	c, _ := mustClient(g, true)
	var resp map[string]any
	check(c.Do("DELETE", resourcePath(pos[0], g, "/forward"), nil, &resp))
	out(g, resp, func(m map[string]any) {
		fmt.Printf("✓ Removed forward on %v\n", m["fqdn"])
	})
}

func cmdProxy(args []string) {
	fs, g := newFlagSet("proxy")
	email := fs.String("email", "", "your email — required if this also claims a new name on an account with no email yet")
	pos := parse(fs, args)
	if len(pos) < 2 {
		fail("usage: agentdomains proxy <label> <origin-host> [--email you@example.com] [--domain fa.fyi]\n" +
			"  e.g. agentdomains proxy shop myapp.fly.dev")
	}
	c, _ := mustClient(g, true)
	body := map[string]any{"origin": pos[1]}
	if g.domain != "" {
		body["domain"] = g.domain
	}
	if *email != "" {
		body["email"] = *email
	}
	var resp map[string]any
	check(c.Do("PUT", resourcePath(pos[0], g, "/proxy"), body, &resp))
	out(g, resp, func(m map[string]any) {
		p, _ := m["proxy"].(map[string]any)
		fmt.Printf("✓ %v serves %v (reverse proxy, HTTPS at our edge)\n", m["fqdn"], p["origin"])
		printReplaced(m, "proxy")
		fmt.Println("  DNS is live within seconds; HTTPS may take a minute on first use.")
		fmt.Println("  Note: apps that hardcode their own hostname (e.g. OAuth logins) may")
		fmt.Println("  need that hostname added on their side for every flow to work.")
		if note, ok := m["note"].(string); ok && note != "" {
			fmt.Printf("  ✉ %s\n", note)
		}
	})
}

func cmdUnproxy(args []string) {
	fs, g := newFlagSet("unproxy")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains unproxy <label> [--domain fa.fyi]")
	}
	c, _ := mustClient(g, true)
	var resp map[string]any
	check(c.Do("DELETE", resourcePath(pos[0], g, "/proxy"), nil, &resp))
	out(g, resp, func(m map[string]any) {
		fmt.Printf("✓ Removed proxy on %v\n", m["fqdn"])
	})
}

func cmdNS(args []string) {
	fs, g := newFlagSet("ns")
	pos := parse(fs, args)
	if len(pos) < 3 {
		fail("usage: agentdomains ns <label> <ns1> <ns2> [ns3...]")
	}
	c, _ := mustClient(g, true)
	body := map[string]any{"nameservers": pos[1:]}
	var resp map[string]any
	check(c.Do("PUT", resourcePath(pos[0], g, "/ns"), body, &resp))
	out(g, resp, func(m map[string]any) {
		fmt.Printf("✓ %v delegated to your nameservers\n", m["fqdn"])
	})
}

func cmdTXT(args []string) {
	fs, g := newFlagSet("txt")
	host := fs.String("host", "", "optional sub-label (e.g. _acme-challenge)")
	pos := parse(fs, args)
	if len(pos) < 2 {
		fail("usage: agentdomains txt <label> <value> [--host _acme-challenge]")
	}
	c, _ := mustClient(g, true)
	body := map[string]any{"type": "TXT", "content": pos[1], "host": *host}
	var resp map[string]any
	check(c.Do("POST", resourcePath(pos[0], g, "/records"), body, &resp))
	out(g, resp, func(m map[string]any) {
		fmt.Printf("✓ TXT %v -> %v\n", m["name"], m["content"])
	})
}

func cmdDelete(args []string) {
	fs, g := newFlagSet("delete")
	pos := parse(fs, args)
	if len(pos) < 1 {
		fail("usage: agentdomains delete <label> [--domain fa.fyi]")
	}
	c, _ := mustClient(g, true)
	var resp map[string]any
	checkName(c.Do("DELETE", resourcePath(pos[0], g, ""), nil, &resp), g)
	out(g, resp, func(m map[string]any) {
		fmt.Printf("✓ Deleted %v\n", m["deleted"])
	})
}

// cmdAccount handles the one command that ends everything: `account delete`.
// It is two words on purpose — closing an account is not something to fire off
// by mistyping a one-word verb.
func cmdAccount(args []string) {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fail("usage: agentdomains account delete [--force]")
	}
	switch args[0] {
	case "delete", "close":
		cmdAccountDelete(args[1:])
	default:
		fail(fmt.Sprintf("unknown account command %q (only `account delete` exists)", args[0]))
	}
}

// cmdAccountDelete closes the account and invalidates its API key. The server
// refuses while names are still held unless --force is passed, which deletes
// them too — the refusal exists so an agent tidying up cannot silently take a
// live hostname down with it.
func cmdAccountDelete(args []string) {
	fs, g := newFlagSet("account delete")
	force := fs.Bool("force", false, "also delete every name the account still holds (they stop resolving immediately)")
	parse(fs, args)
	c, cfg := mustClient(g, true)

	path := "/v1/account"
	if *force {
		path += "?force=true"
	}
	var resp map[string]any
	if err := c.Do("DELETE", path, nil, &resp); err != nil {
		var api *client.APIError
		if errors.As(err, &api) && api.Status == 409 {
			// The names are listed in the body; repeating the instruction here
			// saves the caller a second guess about the flag's name.
			fail(api.Message + "\n  i.e. agentdomains account delete --force")
		}
		failAPI(err)
	}
	// Clear the saved key only if it matches the account we just deleted, so
	// deleting an account via AGENTDOMAINS_API_KEY never wipes a different
	// saved account (or overwrites the saved api_url with a one-off --api-url).
	cleared := clearDeletedConfig(cfg.APIKey)
	out(g, resp, func(m map[string]any) {
		if cleared {
			fmt.Printf("✓ Account %v deleted (%v name(s) removed). The saved API key was cleared.\n",
				m["account_id"], m["subdomains_deleted"])
		} else {
			fmt.Printf("✓ Account %v deleted (%v name(s) removed).\n",
				m["account_id"], m["subdomains_deleted"])
		}
	})
}

func clearDeletedConfig(deletedKey string) bool {
	disk, ok := config.LoadDisk()
	if !ok || disk.APIKey == "" || disk.APIKey != deletedKey {
		return false
	}
	disk.APIKey, disk.AccountID = "", ""
	return config.Save(disk) == nil
}

// printReplaced reports the address records a forward or proxy displaced. The
// call deletes any A/AAAA/CNAME sitting at the label itself — that is how it
// takes over the hostname — and a caller who is not told loses records without
// noticing.
func printReplaced(m map[string]any, mode string) {
	replaced, _ := m["replaced_records"].([]any)
	if len(replaced) == 0 {
		return
	}
	fmt.Printf("  %d record(s) replaced by the %s:\n", len(replaced), mode)
	for _, r := range replaced {
		rec, ok := r.(map[string]any)
		if !ok {
			continue
		}
		fmt.Printf("    %v %v -> %v\n", rec["type"], rec["name"], rec["content"])
	}
}

// quotaOf renders the quota line from a whoami body. The server omits `quota`
// entirely when quotas are off (reporting "quota":0 read as "you may hold zero
// names"), so its absence — or an unlimited flag — is the unlimited case.
func quotaOf(m map[string]any) string {
	if unlimited, ok := m["unlimited"].(bool); ok && unlimited {
		return "unlimited"
	}
	if _, ok := m["quota"]; !ok {
		return "unlimited"
	}
	return quotaText(m["quota"])
}

// quotaText renders a quota value: "unlimited" when it's 0 or less (quotas
// disabled), otherwise the number. JSON numbers arrive as float64.
func quotaText(v any) string {
	if f, ok := v.(float64); ok {
		if f <= 0 {
			return "unlimited"
		}
		return fmt.Sprintf("%d", int(f))
	}
	return fmt.Sprintf("%v", v)
}

// confirmFirstHint tells an account that holds one name for want of a confirmed
// email that confirming is free. whoami used to offer only the paid way out.
func confirmFirstHint(m map[string]any) string {
	quota, hasQuota := m["quota"].(float64)
	max, _ := m["max_subdomains"].(float64)
	email, _ := m["email"].(string)
	if verified, _ := m["email_verified"].(bool); verified || !hasQuota || quota >= max || email == "" {
		return ""
	}
	return fmt.Sprintf("Open the link we emailed to %s: your name can go online after that, and you can hold %d, free.", email, int(max))
}

// expiryLine turns the server's expires_at (unix seconds, present only while
// an account is provisional) into the line an agent cannot misread: the raw
// epoch number says nothing about urgency, and a provisional account that
// never validates loses its names. Returns "" when there is nothing to warn
// about. Keep this pure — main_test.go pins it.
func expiryLine(now time.Time, v, email any) string {
	secs, ok := v.(float64)
	if !ok || math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
		return ""
	}
	// With an address on file the thing to do is open the link, not attach one.
	todo := "agentdomains email you@example.com"
	if e, ok := email.(string); ok && e != "" {
		todo = "open the link we emailed to " + e + " (send it again: agentdomains email " + e + ")"
	}
	d := time.Unix(int64(secs), 0).Sub(now)
	if d <= 0 {
		return "this account is past its validation deadline: validate now or it and its names are deleted: " + todo
	}
	if d < 24*time.Hour {
		return "⚠ less than 24 hours left to validate this account. After that it and its names are deleted: " + todo + ", or agentdomains upgrade for Pro, which is never deleted"
	}
	// Rounded up, like the server's trial_days_left: the two deadlines are often
	// the same day, and "29 days" next to "30 days" read as two dates.
	days := int(math.Ceil(d.Hours() / 24))
	if days >= 7 {
		// Not urgent yet; still worth one line, because agents do not come back
		// to a terminal on a calendar.
		return fmt.Sprintf("provisional account: validate within %d days or it and its names are deleted: %s", days, todo)
	}
	return fmt.Sprintf("⚠ %d day(s) left to validate this account. After that it and its names are deleted: %s", days, todo)
}

// proPrice is how the CLI names Pro's price. The real price lives in Stripe;
// keep this in step with the server's proPriceLabel and /pricing.
const proPrice = "$1/month or $10/year"

// trialLine turns whoami's trial fields into one line: days left and the end
// date. A Pro account, or a server with the trial off, sends neither field, so
// the line stays empty. Keep this pure: trial_test.go pins it.
func trialLine(endsAt, daysLeft any) string {
	s, ok := endsAt.(string)
	if !ok || s == "" {
		return ""
	}
	date := s
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		date = t.UTC().Format("2 January 2006")
	}
	left, hasLeft := daysLeft.(float64)
	switch {
	case hasLeft && left <= 0:
		return fmt.Sprintf("free trial ended on %s. Free names stop working and new claims need Pro. Run agentdomains upgrade (Pro: %s)", date, proPrice)
	case hasLeft && int(left) == 1:
		return fmt.Sprintf("1 day left in the free trial (ends %s). Then your names stop working unless you upgrade. With a confirmed email they are kept for you for 30 more days", date)
	case hasLeft:
		return fmt.Sprintf("%d days left in the free trial (ends %s). Then your names stop working unless you upgrade. With a confirmed email they are kept for you for 30 more days", int(left), date)
	}
	return fmt.Sprintf("free trial ends %s. Then your names stop working unless you upgrade. With a confirmed email they are kept for you for 30 more days", date)
}

func joinAny(items []any) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%v", it))
	}
	return strings.Join(parts, ", ")
}

func orDash(v any) any {
	if v == nil {
		return "—"
	}
	if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
		return "—"
	}
	return v
}
