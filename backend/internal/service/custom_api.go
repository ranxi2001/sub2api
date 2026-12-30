package service

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/taskprice"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"golang.org/x/net/http/httpguts"
)

// CustomAPI describes an upstream interface that the gateway does not know,
// such as the video tasks of a vendor. Customers call it below
// /apis/<id> with the vendor's own paths and bodies, so the vendor's
// documentation and SDKs keep working.
type CustomAPI struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled,omitempty"`
	Note     string `json:"note,omitempty"`

	Auth    CustomAPIAuth     `json:"auth"`
	Headers []CustomAPIHeader `json:"headers,omitempty"`

	Submit CustomAPICall `json:"submit"`
	// ModelParam is where the body names the model. Model is used when the
	// request names none, for vendors with one model per interface.
	ModelParam string `json:"model_param,omitempty"`
	Model      string `json:"model,omitempty"`

	// Async interfaces answer with a task. Query asks how it is going, and
	// Others are further calls about one task, such as cancelling it.
	Async  bool            `json:"async"`
	Query  *CustomAPICall  `json:"query,omitempty"`
	Others []CustomAPICall `json:"others,omitempty"`

	Response      CustomAPIResponse       `json:"response"`
	Usage         CustomAPIUsage          `json:"usage"`
	UsageProfiles []CustomAPIUsageProfile `json:"usage_profiles,omitempty"`
	TaskPrices    []taskprice.Profile     `json:"task_prices,omitempty"`
}

type CustomAPIAuth struct {
	In     string `json:"in"` // "bearer", "header", "query" or "none"
	Name   string `json:"name,omitempty"`
	Prefix string `json:"prefix,omitempty"`
}

type CustomAPIHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// CustomAPICall is one address below the account's base URL. The path can have
// parts such as {task_id}, {model} or {kind}, and a query. Body is what the
// gateway itself sends when it asks about a task with a method that has one.
type CustomAPICall struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// CustomAPIResponse says where the answers have the fields that matter. A path
// is written like data.0.url, and # stands for every entry of a list.
type CustomAPIResponse struct {
	TaskID string `json:"task_id,omitempty"`
	Status string `json:"status,omitempty"`
	// Values of the status. Everything else means that the task is running.
	Succeeded []string `json:"succeeded,omitempty"`
	Failed    []string `json:"failed,omitempty"`
	Result    string   `json:"result,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// CustomAPIUsage is what the customer pays for: one request, a measured
// quantity such as seconds, or tokens. The price itself is in the price list.
type CustomAPIUsage struct {
	Kind string `json:"kind"` // "request", "units" or "tokens"

	// The first of these that exists is the quantity.
	ResponsePath string  `json:"response_path,omitempty"`
	RequestPath  string  `json:"request_path,omitempty"`
	Default      float64 `json:"default,omitempty"`
	// They turn milliseconds into seconds, for instance. A vendor can take
	// seconds and answer in milliseconds, so each side has its own.
	Divide        float64 `json:"divide,omitempty"`
	RequestDivide float64 `json:"request_divide,omitempty"`
	Unit          string  `json:"unit,omitempty"`

	InputPath  string `json:"input_path,omitempty"` // Includes cached tokens.
	CachedPath string `json:"cached_path,omitempty"`
	OutputPath string `json:"output_path,omitempty"`
}

func invalidCustomAPI(id, message string) error {
	return infraerrors.BadRequest("INVALID_CUSTOM_API", message).WithMetadata(map[string]string{"id": id})
}

const (
	CustomAPIPerRequest = "request"
	CustomAPIPerUnit    = "units"
	CustomAPIPerToken   = "tokens"

	customTaskID = "task_id"
	customModel  = "model"

	maxCustomAPIs       = 100
	maxCustomAPIOthers  = 20
	maxCustomAPIUnits   = 1e9
	maxCustomTaskIDSize = 256
)

var (
	customAPIID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	customFieldPath  = regexp.MustCompile(`^(#|[A-Za-z0-9_-]{1,64})(\.(#|[A-Za-z0-9_-]{1,64}))*$`)
	customPathPart   = regexp.MustCompile(`\{([a-z_]{1,32})\}`)
	customPathChars  = regexp.MustCompile(`^/[A-Za-z0-9_.~:@!$'()*+,;/-]*$`)
	customQueryName  = regexp.MustCompile(`^[A-Za-z0-9_.\[\]-]{1,64}$`)
	customAPIUnits   = []string{"", "second", "minute", "image", "video", "character", "other"}
	customAPIMethods = []string{http.MethodPost, http.MethodPut, http.MethodGet, http.MethodDelete, http.MethodPatch}
	customNumber     = regexp.MustCompile(`^\s*(\d+(?:\.\d+)?)\s*[A-Za-z]*\s*$`)
)

// CustomAPIRoute is an interface that is ready to serve requests.
type CustomAPIRoute struct {
	CustomAPI
	submit *customCall
	query  *customCall
	others []*customCall
}

type customCall struct {
	CustomAPICall
	path  string // Without the query.
	match *regexp.Regexp
	parts []string
	fixed url.Values // What the query of the address always says.
	// taskParam and taskField name the place of the task ID outside the path.
	taskParam, taskField string
}

func compileCustomAPIs(apis []CustomAPI) (map[string]*CustomAPIRoute, error) {
	if len(apis) > maxCustomAPIs {
		return nil, invalidCustomAPI("", "Use at most 100 custom interfaces.")
	}
	out := make(map[string]*CustomAPIRoute, len(apis))
	for i := range apis {
		api, err := compileCustomAPI(&apis[i])
		if err != nil {
			return nil, err
		}
		if out[api.ID] != nil {
			return nil, invalidCustomAPI(api.ID, "Two custom interfaces have the same ID.")
		}
		out[api.ID] = api
	}
	return out, nil
}

func compileCustomAPI(api *CustomAPI) (*CustomAPIRoute, error) {
	fail := func(message string) (*CustomAPIRoute, error) { return nil, invalidCustomAPI(api.ID, message) }
	api.ID, api.Name = strings.TrimSpace(api.ID), strings.TrimSpace(api.Name)
	if !customAPIID.MatchString(api.ID) {
		return fail("Use lower-case letters, digits and hyphens for the ID, at most 40.")
	}
	if !validRuleName(api.Name) || len(api.Note) > 2000 {
		return fail("Enter a name with at most 40 characters.")
	}
	if message := api.checkAuth(); message != "" {
		return fail(message)
	}
	out := &CustomAPIRoute{}
	var message string
	if out.submit, message = compileCustomCall(&api.Submit); message != "" {
		return fail("Submit address: " + message)
	}
	if out.submit.hasTask() {
		return fail("Submit address: {task_id} does not exist yet when a task is submitted.")
	}
	if out.submit.Method == http.MethodGet || out.submit.Method == http.MethodDelete {
		return fail("Submit address: choose POST, PUT or PATCH.")
	}
	api.ModelParam, api.Model = strings.TrimSpace(api.ModelParam), strings.TrimSpace(api.Model)
	if api.ModelParam != "" && (!customFieldPath.MatchString(api.ModelParam) || strings.Contains(api.ModelParam, "#")) {
		return fail("Enter the model field as a path such as model or input.model.")
	}
	if api.Model != "" && !validCatalogName(api.Model) {
		return fail("Enter a valid model name.")
	}
	if api.ModelParam == "" && api.Model == "" && !slices.Contains(out.submit.parts, customModel) {
		return fail("Say where the request names the model, or enter a model. Its price is what customers pay.")
	}
	if api.Async {
		if api.Query == nil {
			return fail("Enter the address that says how a task is going.")
		}
		if out.query, message = compileCustomCall(api.Query); message == "" {
			message = out.followsTask(out.query)
		}
		if message != "" {
			return fail("Query address: " + message)
		}
		if len(api.Others) > maxCustomAPIOthers {
			return fail("Use at most 20 other addresses.")
		}
		for i := range api.Others {
			call, message := compileCustomCall(&api.Others[i])
			if message == "" {
				message = out.followsTask(call)
			}
			if message != "" {
				return fail("Other address: " + message)
			}
			out.others = append(out.others, call)
		}
	} else {
		api.Query, api.Others = nil, nil
	}
	if message := api.checkResponse(); message != "" {
		return fail(message)
	}
	if message := api.Usage.check(); message != "" {
		return fail(message)
	}
	if message := api.checkUsageProfiles(); message != "" {
		return fail(message)
	}
	if err := validateTaskPrices(api.TaskPrices); err != nil {
		return fail(err.Error())
	}
	out.CustomAPI = *api
	return out, nil
}

func (a *CustomAPI) checkAuth() string {
	a.Auth.Name, a.Auth.Prefix = strings.TrimSpace(a.Auth.Name), strings.TrimSpace(a.Auth.Prefix)
	switch a.Auth.In {
	case "bearer", "none":
		a.Auth.Name, a.Auth.Prefix = "", ""
	case "header":
		if !httpguts.ValidHeaderFieldName(a.Auth.Name) || !httpguts.ValidHeaderFieldValue(a.Auth.Prefix) || len(a.Auth.Name)+len(a.Auth.Prefix) > 200 {
			return "Enter the name of the header that takes the key."
		}
	case "query":
		if !customQueryName.MatchString(a.Auth.Name) {
			return "Enter the name of the query parameter that takes the key."
		}
		a.Auth.Prefix = ""
	default:
		return "Choose where the key goes."
	}
	if len(a.Headers) > 30 {
		return "Use at most 30 headers."
	}
	for i := range a.Headers {
		name, value, err := normalizeHeaderOverrideEntry(a.Headers[i].Name, a.Headers[i].Value)
		if err != nil || name == "" {
			return "Enter valid header names and values. Headers that carry keys or belong to the connection cannot be set here."
		}
		a.Headers[i] = CustomAPIHeader{Name: name, Value: value}
	}
	return ""
}

func (a *CustomAPI) checkResponse() string {
	r := &a.Response
	for _, path := range []*string{&r.TaskID, &r.Status, &r.Result, &r.Error} {
		if *path = strings.TrimSpace(*path); *path != "" && !validCustomField(*path) {
			return "Write a field of the answer as a path such as id or data.0.url."
		}
	}
	for _, values := range []*[]string{&r.Succeeded, &r.Failed} {
		kept := (*values)[:0:0]
		for _, value := range *values {
			if value = strings.TrimSpace(value); value != "" && len(value) <= 100 {
				kept = append(kept, value)
			}
		}
		if len(kept) > 30 {
			return "Use at most 30 status values."
		}
		*values = kept
	}
	if slices.ContainsFunc(r.Succeeded, func(value string) bool { return containsFold(r.Failed, value) }) {
		return "A status cannot mean both success and failure."
	}
	if a.Async && r.TaskID == "" {
		return "Say where the answer has the task ID."
	}
	if a.Async && r.Status == "" && r.Result == "" {
		return "Say where the answer has the status, or the result."
	}
	if r.Status != "" && len(r.Succeeded) == 0 {
		return "Enter the status values that mean success."
	}
	return ""
}

func (u *CustomAPIUsage) check() string {
	for _, path := range []*string{&u.ResponsePath, &u.InputPath, &u.CachedPath, &u.OutputPath} {
		if *path = strings.TrimSpace(*path); *path != "" && !validCustomField(*path) {
			return "Write a field of the answer as a path such as usage.seconds."
		}
	}
	if u.RequestPath = strings.TrimSpace(u.RequestPath); u.RequestPath != "" && !validCustomField(u.RequestPath) {
		return "Write a field of the request as a path such as duration."
	}
	for _, number := range []float64{u.Default, u.Divide, u.RequestDivide} {
		if number != 0 && !validUnits(number) {
			return "Enter a valid quantity."
		}
	}
	if !slices.Contains(customAPIUnits, u.Unit) {
		return "Choose a unit from the list."
	}
	switch u.Kind {
	case CustomAPIPerRequest:
		*u = CustomAPIUsage{Kind: u.Kind}
	case CustomAPIPerUnit:
		if u.ResponsePath == "" && u.RequestPath == "" && u.Default == 0 {
			return "Say where the quantity is: in the answer, in the request, or always the same."
		}
		u.InputPath, u.CachedPath, u.OutputPath = "", "", ""
	case CustomAPIPerToken:
		if u.InputPath == "" && u.OutputPath == "" {
			return "Say where the answer has the token counts."
		}
		*u = CustomAPIUsage{Kind: u.Kind, InputPath: u.InputPath, CachedPath: u.CachedPath, OutputPath: u.OutputPath}
	default:
		return "Choose what customers pay for."
	}
	return ""
}

func compileCustomCall(call *CustomAPICall) (*customCall, string) {
	call.Method = strings.ToUpper(strings.TrimSpace(call.Method))
	if !slices.Contains(customAPIMethods, call.Method) {
		return nil, "choose a method."
	}
	call.Path = strings.TrimSpace(call.Path)
	// People paste the whole address from the vendor's documentation. The
	// host belongs to the account.
	if _, rest, found := strings.Cut(call.Path, "://"); found {
		_, path, _ := strings.Cut(rest, "/")
		call.Path = "/" + path
	}
	path, query, _ := strings.Cut(call.Path, "?")
	plain := customPathPart.ReplaceAllString(path, "x")
	if len(call.Path) > 500 || path == "/" || !customPathChars.MatchString(plain) || strings.Contains(plain, "//") || slices.ContainsFunc(strings.Split(plain, "/"), func(part string) bool { return part == "." || part == ".." }) {
		return nil, "enter a path such as /v1/videos/{task_id}."
	}
	out := &customCall{path: path, fixed: url.Values{}}
	pattern, rest := "", path
	for {
		at := customPathPart.FindStringSubmatchIndex(rest)
		if at == nil {
			break
		}
		name := rest[at[2]:at[3]]
		if slices.Contains(out.parts, name) {
			return nil, "use each part in braces once."
		}
		out.parts = append(out.parts, name)
		// Some vendors have models with a slash in their name.
		group := `([^/]+)`
		if name == customModel {
			group = `(.+)`
		}
		pattern += regexp.QuoteMeta(rest[:at[0]]) + group
		rest = rest[at[1]:]
	}
	out.match = regexp.MustCompile("^" + pattern + regexp.QuoteMeta(rest) + "/?$")
	values, err := url.ParseQuery(query)
	if err != nil {
		return nil, "enter a valid query."
	}
	for name, list := range values {
		if !customQueryName.MatchString(name) || len(list) != 1 {
			return nil, "enter a valid query."
		}
		if list[0] == "{"+customTaskID+"}" && out.taskParam == "" {
			out.taskParam = name
		} else if strings.ContainsAny(list[0], "{}") {
			return nil, "only {task_id} can be a value of the query."
		} else {
			out.fixed.Set(name, list[0])
		}
	}
	if call.Method == http.MethodGet || call.Method == http.MethodDelete {
		call.Body = nil
	}
	if len(call.Body) > 0 && string(call.Body) != "null" {
		if len(call.Body) > maxRewriteValueBytes || !gjson.ValidBytes(call.Body) || !gjson.ParseBytes(call.Body).IsObject() {
			return nil, "enter the body as a JSON object."
		}
		out.taskField = findTaskField(gjson.ParseBytes(call.Body), "")
	} else {
		call.Body = nil
	}
	out.CustomAPICall = *call
	return out, ""
}

func findTaskField(at gjson.Result, path string) string {
	found := ""
	at.ForEach(func(key, value gjson.Result) bool {
		name := path + key.String()
		if value.IsObject() {
			found = findTaskField(value, name+".")
		} else if value.Type == gjson.String && value.String() == "{"+customTaskID+"}" && customFieldPath.MatchString(name) {
			found = name
		}
		return found == ""
	})
	return found
}

func (c *customCall) hasTask() bool {
	return slices.Contains(c.parts, customTaskID) || c.taskParam != "" || c.taskField != ""
}

// followsTask checks that a call about a task can be made from what is known
// of the task.
func (a *CustomAPIRoute) followsTask(call *customCall) string {
	if !call.hasTask() {
		return "write {task_id} where the task ID goes."
	}
	for _, part := range call.parts {
		if part != customTaskID && part != customModel && !slices.Contains(a.submit.parts, part) {
			return "the submit address has no {" + part + "}."
		}
	}
	return ""
}

func validCustomField(path string) bool {
	return len(path) <= 200 && strings.Count(path, ".") < 12 && customFieldPath.MatchString(path)
}

func validUnits(value float64) bool {
	return value > 0 && value <= maxCustomAPIUnits && !math.IsNaN(value)
}

func containsFold(list []string, value string) bool {
	return slices.ContainsFunc(list, func(item string) bool { return strings.EqualFold(item, value) })
}

// CustomAPIMatch is what a customer's call means.
type CustomAPIMatch struct {
	Submit bool
	// Query is true for the question how a task is going, false for another
	// call about it.
	Query  bool
	TaskID string
	Parts  map[string]string
	call   *customCall
}

// Match finds the call for a request. Nil means that the interface has none.
func (a *CustomAPIRoute) Match(method, path string, query url.Values, body []byte) *CustomAPIMatch {
	calls := append([]*customCall{a.submit}, a.others...)
	if a.query != nil {
		calls = slices.Insert(calls, 1, a.query)
	}
	for i, call := range calls {
		if call.Method != method {
			continue
		}
		found := call.match.FindStringSubmatch(path)
		if found == nil || !call.queryMatches(query) {
			continue
		}
		match := &CustomAPIMatch{Submit: i == 0, Query: i > 0 && call == a.query, Parts: make(map[string]string, len(call.parts)), call: call}
		safe := true
		for j, name := range call.parts {
			match.Parts[name] = found[j+1]
			safe = safe && safeCustomPart(name, found[j+1])
		}
		if !safe {
			continue
		}
		if !match.Submit {
			match.TaskID = match.Parts[customTaskID]
			if call.taskParam != "" {
				match.TaskID = query.Get(call.taskParam)
			} else if call.taskField != "" {
				match.TaskID = gjson.GetBytes(body, call.taskField).String()
			}
			if match.TaskID == "" || len(match.TaskID) > maxCustomTaskIDSize {
				continue
			}
		}
		return match
	}
	return nil
}

func (c *customCall) queryMatches(query url.Values) bool {
	for name := range c.fixed {
		if query.Get(name) != c.fixed.Get(name) {
			return false
		}
	}
	return true
}

func safeCustomPart(name, value string) bool {
	if name == customModel {
		parts := strings.Split(value, "/")
		return len(parts) <= maxUpstreamPathSegments && !slices.ContainsFunc(parts, func(part string) bool { return !isSafeUpstreamPathSegment(part) })
	}
	return safeCustomTaskID(value)
}

// safeCustomTaskID also accepts what isSafeUpstreamPathSegment does not and
// url.PathEscape handles. A task ID comes from the upstream itself.
func safeCustomTaskID(value string) bool {
	return value != "" && len(value) <= maxCustomTaskIDSize && value != "." && value != ".." && !strings.ContainsAny(value, "/\\?#%") &&
		strings.IndexFunc(value, func(r rune) bool { return r <= 32 || r == 127 }) < 0
}

// CheckBody refuses a body that the gateway and the upstream could read in two
// ways. Otherwise a customer could pay for one model and use another, or name
// two tasks of which only one is their own.
func (a *CustomAPIRoute) CheckBody(match *CustomAPIMatch, body []byte) string {
	field := match.call.taskField
	if match.Submit {
		field = a.ModelParam
	}
	if len(body) == 0 {
		return ""
	}
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		if field != "" {
			return "Send the request body as a JSON object"
		}
		return ""
	}
	if name := repeatedField(gjson.ParseBytes(body)); name != "" {
		return "The request body has the field \"" + name + "\" more than once"
	}
	at := gjson.ParseBytes(body)
	for _, name := range strings.Split(field, ".") {
		if field == "" || !at.IsObject() {
			break
		}
		next, other := at.Get(name), ""
		at.ForEach(func(key, _ gjson.Result) bool {
			if key.String() != name && strings.EqualFold(key.String(), name) {
				other = key.String()
			}
			return other == ""
		})
		if other != "" {
			return "Write the field \"" + other + "\" as \"" + name + "\""
		}
		at = next
	}
	return ""
}

// repeatedField finds an object with one name twice, also in another case,
// because some servers read names without regard to it.
func repeatedField(value gjson.Result) string {
	if !value.IsObject() && !value.IsArray() {
		return ""
	}
	found := ""
	seen := map[string]bool{}
	object := value.IsObject()
	value.ForEach(func(key, item gjson.Result) bool {
		if name := strings.ToLower(key.String()); object && seen[name] {
			found = key.String()
		} else {
			seen[name] = object
			found = repeatedField(item)
		}
		return found == ""
	})
	return found
}

// ModelOf returns the model that the request names, or the interface's own.
func (a *CustomAPIRoute) ModelOf(match *CustomAPIMatch, body []byte) string {
	if model := match.Parts[customModel]; model != "" {
		return model
	}
	if a.ModelParam != "" {
		if model := gjson.GetBytes(body, a.ModelParam); model.Type == gjson.String && strings.TrimSpace(model.String()) != "" {
			return strings.TrimSpace(model.String())
		}
	}
	return a.Model
}

// WithModel names the upstream's model in the request.
func (a *CustomAPIRoute) WithModel(match *CustomAPIMatch, body []byte, model string) (map[string]string, []byte, error) {
	parts := make(map[string]string, len(match.Parts))
	for name, value := range match.Parts {
		parts[name] = value
	}
	if parts[customModel] != "" {
		if !safeCustomPart(customModel, model) {
			return nil, nil, invalidCustomAPI(a.ID, "The upstream model name cannot be part of an address.")
		}
		parts[customModel] = model
	}
	// The interface's own model has to be in the request, too.
	if current := gjson.GetBytes(body, a.ModelParam); a.ModelParam != "" && (current.Type != gjson.String || current.String() != model) {
		next, err := sjson.SetBytes(body, a.ModelParam, model)
		return parts, next, err
	}
	return parts, body, nil
}

// address builds the upstream URL of a call.
func (c *customCall) address(base string, parts map[string]string, taskID string) (*url.URL, error) {
	target, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	path := customPathPart.ReplaceAllStringFunc(c.path, func(part string) string {
		name := part[1 : len(part)-1]
		if name == customTaskID {
			return url.PathEscape(taskID)
		}
		if name == customModel {
			return parts[name]
		}
		return url.PathEscape(parts[name])
	})
	// A base URL such as https://host/v1 already has the start of /v1/videos.
	prefix := strings.TrimRight(target.EscapedPath(), "/")
	if prefix != "" && !strings.HasPrefix(path, prefix+"/") {
		path = prefix + path
	}
	if target.Path, err = url.PathUnescape(path); err != nil {
		return nil, err
	}
	target.RawPath = path
	query := target.Query()
	for name := range c.fixed {
		query.Set(name, c.fixed.Get(name))
	}
	if c.taskParam != "" {
		query.Set(c.taskParam, taskID)
	}
	target.RawQuery = query.Encode()
	return target, nil
}

const (
	CustomTaskRunning   = "running"
	CustomTaskSucceeded = "succeeded"
	CustomTaskFailed    = "failed"
)

// CustomAPIReading is what the gateway understands of an answer.
type CustomAPIReading struct {
	TaskID string `json:"task_id,omitempty"`
	Status string `json:"status,omitempty"`
	State  string `json:"state"`
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Read never fails: what is missing stays empty, and the task is running.
func (a *CustomAPIRoute) Read(body []byte) CustomAPIReading {
	r := a.Response
	out := CustomAPIReading{
		TaskID: customField(body, r.TaskID), Status: customField(body, r.Status), State: CustomTaskRunning,
		Result: shortField(customField(body, r.Result)), Error: shortField(customField(body, r.Error)),
	}
	switch {
	case r.Status != "" && containsFold(r.Succeeded, out.Status):
		out.State = CustomTaskSucceeded
	case r.Status != "" && containsFold(r.Failed, out.Status):
		out.State = CustomTaskFailed
	case r.Status == "" && !a.Async:
		out.State = CustomTaskSucceeded
	case r.Status == "" && out.Result != "":
		out.State = CustomTaskSucceeded
	case r.Status != "" && !a.Async:
		out.State = CustomTaskFailed
	}
	return out
}

func customField(body []byte, path string) string {
	if path == "" {
		return ""
	}
	value := gjson.GetBytes(body, path)
	for value.IsArray() {
		list := value.Array()
		if len(list) == 0 {
			return ""
		}
		value = list[0]
	}
	if value.Type == gjson.Null {
		return ""
	}
	return strings.TrimSpace(value.String())
}

// CustomAPIMeter is a measured quantity.
type CustomAPIMeter struct {
	TaskPrice        *taskprice.Snapshot `json:"task_price,omitempty"`
	EstimateRetained bool                `json:"estimate_retained,omitempty"`
	Kind             string              `json:"kind"`
	Unit             string              `json:"unit,omitempty"`
	Units            float64             `json:"units,omitempty"`
	Input            int                 `json:"input,omitempty"`
	Cached           int                 `json:"cached,omitempty"`
	Output           int                 `json:"output,omitempty"`
}

// Measured is false when the answer has none of the fields that say how much
// was used. Nothing can be charged then.
func (m CustomAPIMeter) Measured() bool {
	if m.Kind == customAPIFormula {
		return m.TaskPrice != nil
	}
	return m.Units > 0 || m.Input+m.Output > 0
}

// countsUnits is true for a price per second, image, request and so on.
func (m *CustomAPIMeter) countsUnits() bool { return m != nil && m.Kind != CustomAPIPerToken }

// Expect measures a request before its answer is known.
func (a *CustomAPIRoute) Expect(request []byte) CustomAPIMeter {
	meter := CustomAPIMeter{Kind: a.Usage.Kind, Unit: a.Usage.Unit}
	switch a.Usage.Kind {
	case CustomAPIPerRequest:
		meter.Units = 1
	case CustomAPIPerUnit:
		if meter.Units = scaled(customQuantity(request, a.Usage.RequestPath), a.Usage.RequestDivide); meter.Units <= 0 {
			meter.Units = a.Usage.Default
		}
	}
	return meter
}

// Measure reads the quantity from the final answer. What the answer does not
// say stays as the request expected it.
func (a *CustomAPIRoute) Measure(expected CustomAPIMeter, response []byte) CustomAPIMeter {
	if expected.Kind == customAPIFormula {
		return expected.measureTaskPrice(response)
	}
	meter := expected
	switch a.Usage.Kind {
	case CustomAPIPerUnit:
		if units := customQuantity(response, a.Usage.ResponsePath); units > 0 {
			meter.Units = scaled(units, a.Usage.Divide)
		}
	case CustomAPIPerToken:
		// The events of a stream can name them one by one, and end without any.
		for path, count := range map[string]*int{a.Usage.InputPath: &meter.Input, a.Usage.OutputPath: &meter.Output, a.Usage.CachedPath: &meter.Cached} {
			if found := customQuantity(response, path); found > 0 {
				*count = int(found)
			}
		}
		meter.Cached = min(meter.Input, meter.Cached)
	}
	return meter
}

func scaled(units, divide float64) float64 {
	if divide > 0 {
		return units / divide
	}
	return units
}

// customQuantity reads a number, a text such as "5" or "5s", or the sum of a
// list. A path that ends in # counts the entries of a list.
func customQuantity(body []byte, path string) float64 {
	if path == "" {
		return 0
	}
	total := 0.0
	var add func(value gjson.Result)
	add = func(value gjson.Result) {
		switch {
		case value.IsArray():
			value.ForEach(func(_, item gjson.Result) bool { add(item); return true })
		case value.Type == gjson.Number:
			total += value.Num
		case value.Type == gjson.String:
			if found := customNumber.FindStringSubmatch(value.String()); found != nil {
				number, _ := strconv.ParseFloat(found[1], 64)
				total += number
			}
		}
	}
	add(gjson.GetBytes(body, path))
	if !validUnits(total) {
		return 0
	}
	return total
}
