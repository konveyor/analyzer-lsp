module github.com/konveyor/analyzer-lsp/external-providers/java-external-provider

go 1.26.0

toolchain go1.26.11

require (
	github.com/go-logr/logr v1.4.4
	github.com/swaggest/openapi-go v0.2.58
	go.lsp.dev/uri v0.3.0
	gopkg.in/yaml.v2 v2.4.0
)

require (
	github.com/hashicorp/go-version v1.6.0
	github.com/konveyor/analyzer-lsp v0.10.0-alpha.2.0.20260611082435-fa39c059f102
	github.com/nxadm/tail v1.4.11
	github.com/sirupsen/logrus v1.9.3
	github.com/vifraa/gopom v1.0.0
)

require (
	github.com/Microsoft/go-winio v0.6.2 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/fsnotify/fsnotify v1.9.0 // indirect
	github.com/golang-jwt/jwt/v5 v5.2.2 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/shopspring/decimal v1.3.1 // indirect
	github.com/swaggest/jsonschema-go v0.3.74 // indirect
	github.com/swaggest/refl v1.3.1 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/otel v1.46.0 // indirect
	go.opentelemetry.io/otel/metric v1.46.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260526163538-3dc84a4a5aaa // indirect
	google.golang.org/grpc v1.83.2 // indirect
	gopkg.in/tomb.v1 v1.0.0-20141024135613-dd632973f1e7 // indirect
)

require (
	github.com/PaesslerAG/gval v1.2.4 // indirect
	github.com/bombsimon/logrusr/v3 v3.1.0
	github.com/cbroglie/mustache v1.4.0 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	go.opentelemetry.io/otel/exporters/jaeger v1.17.0 // indirect
	go.opentelemetry.io/otel/sdk v1.46.0 // indirect
	go.opentelemetry.io/otel/trace v1.46.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
)

replace github.com/konveyor/analyzer-lsp => ../..
