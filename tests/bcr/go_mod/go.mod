// This will stop go mod from descending into this directory.
module github.com/bazelbuild/bazel-gazelle/tests/bcr/go_mod

go 1.26.0

// Validate go.mod replace directives can be properly used:
replace github.com/bmatcuk/doublestar/v4 => github.com/bmatcuk/doublestar/v4 v4.9.1

require (
	example.org/collision/mangle v1.0.0
	example.org/collision_mangle v1.0.0
	example.org/hello v1.0.0
	example.org/manifestfixture v1.0.0
	example.org/proto_compat v1.0.0
	github.com/DataDog/sketches-go v1.4.1
	github.com/bazelbuild/buildtools v0.0.0-20251031164759-f48b23493530
	github.com/bazelbuild/rules_go v0.59.0
	// NOTE: keep <4.7.0 to test the 'replace'
	github.com/bmatcuk/doublestar/v4 v4.6.0
	github.com/cloudflare/circl v1.3.8
	github.com/envoyproxy/protoc-gen-validate v1.3.3
	github.com/fmeum/dep_on_gazelle v1.0.0
	github.com/google/go-jsonnet v0.20.0
	github.com/google/safetext v0.0.0-20220905092116-b49f7bc46da2
	github.com/stretchr/testify v1.8.0
	golang.org/x/sys v0.48.0
	google.golang.org/genproto v0.0.0-20250115164207-1a7da9e5054f
	google.golang.org/genproto/googleapis/bytestream v0.0.0-20250929231259-57b25ae835d4
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/BurntSushi/toml v1.4.1-0.20240526193622-a339e1f7089c // indirect
	github.com/bazelbuild/bazel-gazelle v0.30.0 // indirect
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	golang.org/x/exp/typeparams v0.0.0-20231108232855-2478ac86f678 // indirect
	golang.org/x/mod v0.41.0 // indirect
	golang.org/x/net v0.60.0 // indirect
	golang.org/x/sync v0.23.0 // indirect
	golang.org/x/text v0.42.0 // indirect
	golang.org/x/tools v0.49.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260921155816-b14227669459 // indirect
	google.golang.org/grpc v1.86.0 // indirect
	gopkg.in/yaml.v2 v2.2.7 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
	honnef.co/go/tools v0.6.1 // indirect
	mvdan.cc/gofumpt v0.9.2 // indirect
	rsc.io/quote v1.5.2 // indirect
	rsc.io/sampler v1.3.0 // indirect
	sigs.k8s.io/yaml v1.1.0 // indirect
)

require (
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/tools/go/expect v0.1.1-deprecated // indirect
)

replace example.org/hello => ../../fixtures/hello

replace example.org/manifestfixture => ../fixtures/café

replace example.org/proto_compat => ../fixtures/proto_compat

replace example.org/collision/mangle => ../fixtures/collision_slash

replace example.org/collision_mangle => ../fixtures/collision_underscore

tool (
	honnef.co/go/tools/cmd/staticcheck
	mvdan.cc/gofumpt
)
