package api

import (
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/productbrand"
)

const openAPIDescription = "OpenPost HTTP API for workspace-scoped social publishing. Use it to inspect accounts and provider readiness, manage media and publications, schedule work, and read publishing results. Every operation still follows token scopes, workspace roles, plan limits, provider capabilities, and destination validation."

// OpenAPIConfig returns the shared public contract metadata used by the server and generator.
// It also installs the problem details error model, so both describe the same errors.
func OpenAPIConfig(version string) huma.Config {
	InstallProblemDetails()
	config := huma.DefaultConfig("OpenPost API", version)
	configureAutomationContract(&config)
	// Huma builds the reference URL while registering routes, before finalization.
	config.Servers = []*huma.Server{{URL: "https://example.com/api/v1"}}
	config.Info.Description = openAPIDescription
	config.Info.TermsOfService = "https://openpo.st/terms"
	config.Info.Contact = &huma.Contact{
		Name:  "OpenPost support",
		URL:   "https://openpo.st/contact",
		Email: "hello@openpo.st",
	}
	config.Info.License = &huma.License{
		Name:       "AGPL-3.0-only",
		Identifier: "AGPL-3.0-only",
	}
	return config
}

// BrandServedContract names PostCC in the contract this server serves at
// /api/v1/openapi.json. The generated contract files keep the upstream
// metadata, which the SDK, the n8n node and the upstream docs build from.
func BrandServedContract(api huma.API) {
	document := api.OpenAPI()
	document.Info.Title = productbrand.Name + " API"
	document.Info.Description = productbrand.Text(openAPIDescription)
	document.Info.TermsOfService = productbrand.TermsURL
	document.Info.Contact = &huma.Contact{
		Name:  productbrand.Name + " support",
		URL:   productbrand.HelpURL,
		Email: productbrand.SupportEmail,
	}
	document.Servers = []*huma.Server{
		{URL: productbrand.AppURL + "/api/v1", Description: "The hosted " + productbrand.Name + " service"},
		{URL: "/api/v1", Description: "The server serving this contract"},
	}
	brandContractText(document)
}

// upstreamExtensionPrefix starts the extension keys the generated contract
// uses; the served contract carries the same values under servedExtensionPrefix.
const (
	upstreamExtensionPrefix = "x-openpost-"
	servedExtensionPrefix   = "x-postcc-"
)

// contractProse are the fields of the contract that hold text for people.
var contractProse = map[string]struct{}{
	"Title": {}, "Summary": {}, "Description": {}, "BearerFormat": {},
}

// contractValues are fields the walk leaves alone: they hold what a request or
// an answer really carries, which a rename would make untrue.
var contractValues = map[string]struct{}{
	"Enum": {}, "Examples": {}, "Example": {}, "Default": {}, "Const": {},
}

// brandContractText names PostCC in every summary and description of the
// served contract and in its extension keys. Paths, field names, enum values,
// and cookie and environment variable names stay as the server uses them.
func brandContractText(document *huma.OpenAPI) {
	seen := map[uintptr]struct{}{}
	brandContractValue(reflect.ValueOf(document), seen)
	if document.Components != nil && document.Components.Schemas != nil {
		for _, schema := range document.Components.Schemas.Map() {
			brandContractValue(reflect.ValueOf(schema), seen)
		}
	}
	for _, tag := range document.Tags {
		tag.Name = productbrand.Text(tag.Name)
	}
	// This count is read from the upstream project's repository, so its
	// description must not claim it for PostCC.
	if item := document.Paths["/github-stars"]; item != nil && item.Get != nil {
		item.Get.Summary = "Get the GitHub star count of the open-source project"
		item.Get.Description = "Returns a cached public count for the GitHub repository of the open-source project " + productbrand.Name + " is built on, when GitHub is available."
	}
}

func brandContractValue(value reflect.Value, seen map[uintptr]struct{}) {
	switch value.Kind() {
	case reflect.Pointer:
		if value.IsNil() {
			return
		}
		if _, visited := seen[value.Pointer()]; visited {
			return
		}
		seen[value.Pointer()] = struct{}{}
		brandContractValue(value.Elem(), seen)
	case reflect.Interface:
		if !value.IsNil() {
			brandContractValue(value.Elem(), seen)
		}
	case reflect.Struct:
		for index := range value.NumField() {
			brandContractField(value.Field(index), value.Type().Field(index).Name, seen)
		}
	case reflect.Map:
		for iterator := value.MapRange(); iterator.Next(); {
			brandContractValue(iterator.Value(), seen)
		}
	case reflect.Slice:
		for index := range value.Len() {
			brandContractValue(value.Index(index), seen)
		}
	}
}

// FinalizeOpenAPIContract adds connectivity metadata after routes and schemas are registered.
// Delaying this avoids binding generated schema example URLs to the Hosted service origin.
func FinalizeOpenAPIContract(api huma.API) {
	api.OpenAPI().Servers = []*huma.Server{
		{
			URL:         "https://app.openpo.st/api/v1",
			Description: "OpenPost Hosted service",
		},
		{
			URL:         "/api/v1",
			Description: "The OpenPost instance serving this contract",
		},
	}
}

// brandContractField names the product in one field of the contract: its
// prose, its tags or its extension keys, or whatever the field holds.
func brandContractField(field reflect.Value, name string, seen map[uintptr]struct{}) {
	if _, skip := contractValues[name]; skip || !field.CanSet() {
		return
	}
	if _, prose := contractProse[name]; prose && field.Kind() == reflect.String {
		field.SetString(productbrand.Text(field.String()))
		return
	}
	// An operation's tags are the headings a reference groups it under.
	if tags, ok := field.Interface().([]string); ok && name == "Tags" {
		for index, tag := range tags {
			tags[index] = productbrand.Text(tag)
		}
		return
	}
	if extensions, ok := field.Interface().(map[string]any); ok && name == "Extensions" {
		for key, extension := range extensions {
			if rest, upstream := strings.CutPrefix(key, upstreamExtensionPrefix); upstream {
				delete(extensions, key)
				extensions[servedExtensionPrefix+rest] = extension
			}
		}
		return
	}
	brandContractValue(field, seen)
}
