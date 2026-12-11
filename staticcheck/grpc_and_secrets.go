package staticcheck

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

// GrpcHandlerWithoutPeerEnrichmentAnalyzer warns when a gRPC handler
// method does NOT enrich its slog calls with peer information from
// the incoming context (peer.FromContext, metadata.FromIncomingContext).
//
// Heuristic: a method whose receiver is named *Server or *Service
// (canonical gRPC server pattern), takes (context.Context, *Request)
// and returns (*Response, error), should reference at least one of
// peer.FromContext, metadata.FromIncomingContext, or
// grpc.GetPeerCertificates somewhere in its body. If it does any
// slog call without that context enrichment, warn.
//
// This is project-specific to gRPC consumers. Skipped automatically
// for non-gRPC packages (those that do not import google.golang.org/grpc).
var GrpcHandlerWithoutPeerEnrichmentAnalyzer = &analysis.Analyzer{
	Name: "grpc_handler_missing_peer_enrichment",
	Doc:  "warns when a gRPC handler method logs without enriching context with peer info",
	Run:  runGrpcHandlerWithoutPeerEnrichment,
}

func runGrpcHandlerWithoutPeerEnrichment(pass *analysis.Pass) (any, error) {
	if !packageImports(pass, "google.golang.org/grpc") {
		return nil, nil
	}

	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		for _, decl := range file.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Body == nil || function.Recv == nil {
				continue
			}

			if !isLikelyGrpcServerMethod(function) {
				continue
			}

			if funcReferencesPeerHelper(function.Body) {
				continue
			}

			if !funcContainsAnySlogCall(function.Body) {
				continue
			}

			reportAtf(
				pass,
				file,
				function.Pos(),
				"gRPC handler %s logs without enriching context with peer info; call "+
					"peer.FromContext or metadata.FromIncomingContext",
				function.Name.Name,
			)
		}
	}

	return nil, nil
}

func isLikelyGrpcServerMethod(function *ast.FuncDecl) bool {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return false
	}

	recvName := receiverTypeName(function.Recv.List[0])
	if !strings.HasSuffix(recvName, "Server") && !strings.HasSuffix(recvName, "Service") {
		return false
	}

	if function.Type.Params == nil || len(function.Type.Params.List) < 2 {
		return false
	}

	first := function.Type.Params.List[0]
	sel, valid := first.Type.(*ast.SelectorExpr)
	if !valid {
		return false
	}

	x, valid := sel.X.(*ast.Ident)
	if !valid {
		return false
	}

	if x.Name != contextPackagePath || sel.Sel.Name != "Context" {
		return false
	}

	if function.Type.Results == nil || len(function.Type.Results.List) < 2 {
		return false
	}

	return true
}

func receiverTypeName(field *ast.Field) string {
	t := field.Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}

	id, ok := t.(*ast.Ident)
	if !ok {
		return ""
	}

	return id.Name
}

func funcReferencesPeerHelper(body *ast.BlockStmt) bool {
	if body == nil {
		return false
	}

	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found {
				return false
			}

			call, valid := node.(*ast.CallExpr)
			if !valid {
				return true
			}

			recv, name, valid := selectorName(call.Fun)
			if !valid {
				return true
			}

			switch {
			case recv == "peer" && name == "FromContext":
				found = true
			case recv == "metadata" && (name == "FromIncomingContext" || name == "FromOutgoingContext"):
				found = true
			case recv == "grpc" && name == "GetPeerCertificates":
				found = true
			}

			return !found
		},
	)

	return found
}

func funcContainsAnySlogCall(body *ast.BlockStmt) bool {
	if body == nil {
		return false
	}

	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found {
				return false
			}

			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}

			if isAnyLevelSlogCall(call) {
				found = true

				return false
			}

			return true
		},
	)

	return found
}

// SensitiveFieldInLogAnalyzer warns when slog keyvals include keys
// that look like they carry sensitive material (passwords, tokens,
// keys, secrets).
//
// Heuristic only. False positives expected. The intent is to make
// secret-leakage paths visible in code review.
var SensitiveFieldInLogAnalyzer = &analysis.Analyzer{
	Name: "sensitive_field_in_log",
	Doc:  "warns when slog calls reference keys that look like sensitive material",
	Run:  runSensitiveFieldInLog,
}

// sensitiveKeyPrefixes is intentionally broad. The heuristic looks at
// keyval names in slog calls and warns on anything that looks like
// secret-bearing material. The list is biased toward false-positive
// over false-negative because the cost of a fake match is redacting a
// safe log line, while the cost of a missed match is leaking secrets
// in production logs.
//
// The tokens are matched as substrings AND as prefixes against the
// lowercased keyval name. An LLM trying to launder by renaming
// `password` to `pwd`, `passwd`, `pass`, `secret_value`, etc. lands
// on a different entry in this list. To genuinely launder you would
// need to invent a name that does not contain any sensitive token
// substring, which is itself suspicious in code review.
var sensitiveKeyPrefixes = []string{
	"password",
	"passwd",
	"pwd",
	"pass",
	"secret",
	"secrets",
	"token",
	"tokens",
	"access_token",
	"refresh_token",
	"id_token",
	"apikey",
	"api_key",
	"api-key",
	"private_key",
	"privatekey",
	"private-key",
	"key_pem",
	"keypem",
	"pem",
	"bearer",
	"auth",
	"authorization",
	"authn",
	"authentication",
	"credential",
	"credentials",
	"cred",
	"creds",
	"jwt",
	"session",
	"session_id",
	"cookie",
	"csrf",
	"oauth",
	"client_secret",
	"clientsecret",
	"signature",
	"signing_key",
	"hmac",
	"ssh_key",
	"sshkey",
	"private",
	"privkey",
	"otp",
	"mfa",
	"totp",
	"passcode",
	"pin",
}

func runSensitiveFieldInLog(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		ast.Inspect(
			file,
			func(node ast.Node) bool {
				call, valid := node.(*ast.CallExpr)
				if !valid {
					return true
				}

				fields := slogCallFields(pass.TypesInfo, call)
				reportSensitiveSlogKeys(pass, file, fields)

				return true
			},
		)
	}

	return nil, nil
}

func slogCallFields(info *types.Info, call *ast.CallExpr) []ast.Expr {
	function := slogCallee(info, call)
	if function == nil || call.Ellipsis.IsValid() {
		return nil
	}

	switch function.Name() {
	case debugMethodName, infoMethodName, warnMethodName, errorMethodName,
		debugContextMethodName, infoContextMethodName, warnContextMethodName,
		errorContextMethodName, logMethodName, logAttrsMethodName:
		signature, valid := info.TypeOf(call.Fun).(*types.Signature)
		if !valid || !signature.Variadic() {
			return nil
		}

		// The call site signature includes a receiver for method expressions.
		firstField := signature.Params().Len() - 1
		if firstField < len(call.Args) {
			return call.Args[firstField:]
		}
	}

	return nil
}

func slogCallee(info *types.Info, call *ast.CallExpr) *types.Func {
	function := typeutil.StaticCallee(info, call)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != slogPackagePath {
		return nil
	}

	return function
}

func reportSensitiveSlogKeys(pass *analysis.Pass, file *ast.File, fields []ast.Expr) {
	for len(fields) != 0 {
		field := ast.Unparen(fields[0])
		fields = fields[1:]
		isString := types.Identical(pass.TypesInfo.TypeOf(field), types.Typ[types.String])
		if isString && len(fields) != 0 {
			reportSensitiveSlogKey(pass, file, field)
			fields = fields[1:]

			continue
		}

		switch attribute := field.(type) {
		case *ast.CallExpr:
			reportSensitiveAttributeCall(pass, file, attribute)
		case *ast.CompositeLit:
			reportSensitiveAttributeLiteral(pass, file, attribute)
		}
	}
}

func reportSensitiveAttributeCall(pass *analysis.Pass, file *ast.File, call *ast.CallExpr) {
	function := slogCallee(pass.TypesInfo, call)
	if function == nil || len(call.Args) == 0 {
		return
	}

	signature := function.Signature()
	results := signature.Results()
	if results.Len() != 1 || !isSlogAttrType(results.At(0).Type()) {
		return
	}

	reportSensitiveSlogKey(pass, file, call.Args[0])
	if signature.Variadic() && !call.Ellipsis.IsValid() {
		reportSensitiveSlogKeys(pass, file, call.Args[1:])
	}
}

func reportSensitiveAttributeLiteral(
	pass *analysis.Pass,
	file *ast.File,
	attribute *ast.CompositeLit,
) {
	if !isSlogAttrType(pass.TypesInfo.TypeOf(attribute)) || len(attribute.Elts) == 0 {
		return
	}

	if _, keyed := attribute.Elts[0].(*ast.KeyValueExpr); !keyed {
		reportSensitiveSlogKey(pass, file, attribute.Elts[0])

		return
	}

	for _, element := range attribute.Elts {
		field, valid := element.(*ast.KeyValueExpr)
		if valid && types.ExprString(field.Key) == slogAttrKeyField {
			reportSensitiveSlogKey(pass, file, field.Value)

			return
		}
	}
}

func isSlogAttrType(valueType types.Type) bool {
	named, valid := types.Unalias(valueType).(*types.Named)
	if !valid {
		return false
	}

	declaration := named.Obj()

	return declaration.Pkg() != nil &&
		declaration.Pkg().Path() == slogPackagePath &&
		declaration.Name() == slogAttrTypeName
}

func reportSensitiveSlogKey(pass *analysis.Pass, file *ast.File, expression ast.Expr) {
	key, valid := constantString(pass, expression)
	if !valid {
		return
	}

	lower := strings.ToLower(key)

	for _, prefix := range sensitiveKeyPrefixes {
		if strings.Contains(lower, prefix) {
			reportAtf(
				pass,
				file,
				expression.Pos(),
				"slog key %q looks sensitive; redact or log a summary",
				key,
			)

			return
		}
	}
}

func packageImports(pass *analysis.Pass, importPath string) bool {
	if pass.Pkg == nil {
		return false
	}

	for _, imp := range pass.Pkg.Imports() {
		if imp.Path() == importPath || strings.HasPrefix(imp.Path(), importPath+"/") {
			return true
		}
	}

	return false
}
