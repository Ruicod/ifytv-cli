package ifytvcli

import (
	"errors"
	"flag"
	"strconv"
	"strings"

	"github.com/Ruicod/ifytv-cli/internal/productionplan"
)

func isLibraryCommand(command string) bool {
	return command == "library list" || command == "library save" || command == "library attach"
}

func isCapabilityCommand(command string) bool {
	return command == "capabilities search" || command == "capabilities get"
}

func isProjectExtension(command string) bool {
	return isLibraryCommand(command) || command == "episode validate" ||
		command == "episode revise" || command == "episode review" || command == "episode events" || command == "episode render-status"
}

func addProductionExtensionFlags(f *flag.FlagSet, o *options) {
	p := &o.production
	switch o.command {
	case "capabilities search", "capabilities get":
		catalog := &o.catalog
		f.StringVar(&catalog.kind, "kind", "", "")
		if o.command == "capabilities get" {
			f.StringVar(&catalog.id, "id", "", "")
		} else {
			f.StringVar(&catalog.query, "query", "", "")
			f.StringVar(&catalog.accepts, "accepts", "", "")
			f.StringVar(&catalog.produces, "produces", "", "")
			f.StringVar(&catalog.purpose, "purpose", "", "")
			f.StringVar(&catalog.cursor, "cursor", "", "")
			f.Func("limit", "", func(value string) error {
				limit, err := strconv.Atoi(value)
				if err != nil || limit < 1 || limit > maxCapabilityPageSize {
					return errors.New("invalid page size")
				}
				catalog.limit = limit
				return nil
			})
		}
	case "episode validate":
		f.StringVar(&o.spec, "spec", "", "")
	case "episode events":
		f.StringVar(&p.runID, "run-id", "", "")
		f.Uint64Var(&p.afterSeq, "after-seq", 0, "")
		f.IntVar(&p.eventLimit, "limit", 50, "")
	case "episode render-status":
		f.StringVar(&p.runID, "run-id", "", "")
		f.StringVar(&o.renderID, "render-id", "", "")
	case "episode revise", "episode review":
		f.StringVar(&p.runID, "run-id", "", "")
		f.StringVar(&p.requestID, "request-id", "", "")
		f.StringVar(&o.spec, "spec", "", "")
		if o.command == "episode revise" {
			f.StringVar(&p.planHash, "plan-hash", "", "")
			addRevisionFlag(f, o)
		} else {
			f.StringVar(&o.reviewID, "check-id", "", "")
		}
	case "library list":
		f.StringVar(&o.library.kind, "kind", "", "")
		f.StringVar(&o.library.query, "query", "", "")
		f.StringVar(&o.library.cursor, "cursor", "", "")
	case "library save":
		f.StringVar(&p.requestID, "request-id", "", "")
		f.StringVar(&o.spec, "spec", "", "")
	case "library attach":
		f.StringVar(&p.requestID, "request-id", "", "")
		f.StringVar(&o.library.entity, "entity", "", "")
		f.Uint64Var(&o.library.version, "version", 0, "")
	}
}

func validateProductionExtensionOptions(o *options) *failure {
	if isCapabilityCommand(o.command) {
		if o.command == "capabilities get" && o.catalog.id == "" {
			return fail("usage", "Capability detail requires --kind and --id.")
		}
		return o.catalog.validate()
	}
	if o.command == "episode validate" {
		if o.spec == "" {
			return fail("usage", "Episode validate requires --spec FILE.")
		}
		if o.project == "" && o.authorizationID == "" {
			o.command = "episode validate-local"
			return nil
		}
		if o.project == "" || o.authorizationID == "" {
			return fail("usage", "Site preflight requires --project and --authorization-id together.")
		}
	}

	project, problem := projectTarget(o.project)
	if problem != nil {
		return problem
	}
	o.project = project
	p := &o.production
	for _, id := range []*string{&p.runID, &p.requestID, &o.reviewID, &o.renderID} {
		if *id != "" && !validUUID(*id) {
			return fail("usage", "Use UUIDs for run, request, render and review check IDs.")
		}
		*id = strings.ToLower(*id)
	}
	switch o.command {
	case "episode revise":
		p.planHash = strings.ToLower(p.planHash)
		if p.runID == "" || p.requestID == "" || o.revision == 0 || !validHash(p.planHash) || o.spec == "" {
			return fail("usage", "Episode revise requires --run-id, --request-id, --revision, --plan-hash and --spec.")
		}
	case "episode review":
		if p.runID == "" || (o.reviewID == "" && (o.spec == "" || p.requestID == "")) ||
			(o.reviewID != "" && (o.spec != "" || p.requestID != "")) {
			return fail("usage", "Episode review requires --run-id and either --check-id UUID or --spec FILE with --request-id UUID.")
		}
	case "episode events":
		if p.runID == "" || p.eventLimit < 1 || p.eventLimit > 200 {
			return fail("usage", "Episode events requires --run-id UUID and a page size between 1 and 200.")
		}
	case "episode render-status":
		if p.runID == "" || o.renderID == "" {
			return fail("usage", "Episode render-status requires --run-id UUID and --render-id UUID.")
		}
	case "library list":
		v := o.library
		if (v.kind != "" && !validLibraryKind(v.kind)) ||
			(v.query != "" && (!validProductionText(v.query, 512) || !validProductionCursor(v.query))) ||
			!validProductionCursor(v.cursor) {
			return fail("usage", "Use a valid kind, query and returned cursor to search the asset library.")
		}
	case "library save":
		if o.spec == "" || p.requestID == "" {
			return fail("usage", "Library save requires --spec FILE and --request-id UUID.")
		}
	case "library attach":
		if !productionplan.ValidEntityID(o.library.entity) || o.library.version == 0 || p.requestID == "" {
			return fail("usage", "Library attach requires --entity ID, --version N and --request-id UUID.")
		}
	}
	return nil
}
