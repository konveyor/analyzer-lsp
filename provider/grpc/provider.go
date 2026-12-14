package grpc

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"time"

	"github.com/go-logr/logr"
	reflectClient "github.com/jhump/protoreflect/grpcreflect"
	"github.com/konveyor/analyzer-lsp/progress"
	"github.com/konveyor/analyzer-lsp/progress/collector"
	"github.com/konveyor/analyzer-lsp/provider"
	"github.com/konveyor/analyzer-lsp/provider/grpc/socket"
	pb "github.com/konveyor/analyzer-lsp/provider/internal/grpc"
	"github.com/phayes/freeport"
	"go.lsp.dev/uri"
	"golang.org/x/oauth2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/credentials/oauth"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/structpb"
)

type grpcProvider struct {
	Client    pb.ProviderServiceClient
	log       logr.Logger
	ctx       context.Context
	conn      *grpc.ClientConn
	config    provider.Config
	cancelCmd context.CancelFunc
	progress  *progress.Progress

	serviceClients []provider.ServiceClient
}

var _ provider.InternalProviderClient = &grpcProvider{}

// convertTypedSlices recursively converts typed slices (e.g., []string, []int) to []interface{}
// to ensure compatibility with structpb.NewStruct() which only accepts []interface{}.
// This allows callers to use natural Go types without needing to know about protobuf marshaling internals.
func convertTypedSlices(data map[string]interface{}) map[string]interface{} {
	if data == nil {
		return nil
	}

	result := make(map[string]interface{}, len(data))
	for key, value := range data {
		result[key] = convertValue(value)
	}
	return result
}

// convertValue recursively converts a value, handling slices, maps, and primitive types.
func convertValue(value interface{}) interface{} {
	if value == nil {
		return nil
	}

	v := reflect.ValueOf(value)

	// Check for typed nil (e.g., nil map, nil slice, nil pointer)
	// This ensures nil maps are marshaled as null instead of empty structs
	// Note: Arrays are never nil, so we exclude them from this check
	if v.Kind() == reflect.Ptr || v.Kind() == reflect.Map || v.Kind() == reflect.Slice {
		if v.IsNil() {
			return nil
		}
	}

	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		// If it's already []interface{}, check if nested conversion is needed
		if slice, ok := value.([]interface{}); ok {
			// Check if any element needs conversion to avoid unnecessary allocation
			needsConversion := false
			for _, elem := range slice {
				if requiresConversion(elem) {
					needsConversion = true
					break
				}
			}
			if !needsConversion {
				return slice
			}
			// Convert elements that need it
			result := make([]interface{}, len(slice))
			for i, elem := range slice {
				result[i] = convertValue(elem)
			}
			return result
		}

		// Convert typed slice to []interface{}
		length := v.Len()
		result := make([]interface{}, length)
		for i := 0; i < length; i++ {
			result[i] = convertValue(v.Index(i).Interface())
		}
		return result

	case reflect.Map:
		// Handle nested maps
		if m, ok := value.(map[string]interface{}); ok {
			return convertTypedSlices(m)
		}
		// Handle other map types (rare, as ProviderSpecificConfig is map[string]interface{})
		// Convert keys to strings using fmt.Sprintf for consistency with protobuf expectations
		result := make(map[string]interface{})
		iter := v.MapRange()
		for iter.Next() {
			key := iter.Key().Interface()
			keyStr := fmt.Sprintf("%v", key)
			result[keyStr] = convertValue(iter.Value().Interface())
		}
		return result

	default:
		// Primitive types and other values pass through unchanged
		return value
	}
}

// requiresConversion checks if a value needs type conversion for protobuf compatibility.
func requiresConversion(value interface{}) bool {
	if value == nil {
		return false
	}

	v := reflect.ValueOf(value)

	// Typed nil values don't need conversion
	// Note: Arrays are never nil, so we exclude them from this check
	if v.Kind() == reflect.Ptr || v.Kind() == reflect.Map || v.Kind() == reflect.Slice {
		if v.IsNil() {
			return false
		}
	}

	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		// Typed slices need conversion, []interface{} might have nested structures
		if _, ok := value.([]interface{}); ok {
			// Check elements for nested structures
			slice := value.([]interface{})
			for _, elem := range slice {
				if requiresConversion(elem) {
					return true
				}
			}
			return false
		}
		// Any other slice type needs conversion
		return true

	case reflect.Map:
		// Maps always need recursive processing
		return true

	default:
		// Primitives don't need conversion
		return false
	}
}

func NewGRPCClient(config provider.Config, log logr.Logger, progress *progress.Progress) (provider.InternalProviderClient, error) {
	log = log.WithName(config.Name)
	log = log.WithValues("provider", "grpc")
	ctxCmd, cancelCmd := context.WithCancel(context.Background())
	conn, _, err := start(ctxCmd, config, log)
	if err != nil {
		cancelCmd()
		return nil, err
	}
	refCltCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	services, err := checkServicesRunning(conn, startupTimeout(config), log)
	if err != nil {
		log.Error(err, "failed to check if services are running")
		if conn != nil {
			conn.Close()
		}
		cancelCmd()
		return nil, err
	}
	foundCodeSnip := false
	foundDepResolve := false
	for _, s := range services {
		// TODO: Make consts
		if s == "provider.ProviderCodeLocationService" {
			foundCodeSnip = true
		}
		if s == "provider.ProviderDependencyLocationService" {
			foundDepResolve = true
		}
	}
	// Always need these
	provierClient := pb.NewProviderServiceClient(conn)
	gp := grpcProvider{
		Client:         provierClient,
		log:            log,
		ctx:            refCltCtx,
		conn:           conn,
		config:         config,
		cancelCmd:      cancelCmd,
		serviceClients: []provider.ServiceClient{},
		progress:       progress,
	}
	if foundCodeSnip && foundDepResolve {
		// create the clients, create the struct that will have all the methods

		cspc := pb.NewProviderCodeLocationServiceClient(conn)
		dlrc := pb.NewProviderDependencyLocationServiceClient(conn)

		return struct {
			*grpcProvider
			*codeSnipProviderClient
			*dependencyLocationResolverClient
		}{
			grpcProvider: &gp,
			codeSnipProviderClient: &codeSnipProviderClient{
				client: cspc,
			},
			dependencyLocationResolverClient: &dependencyLocationResolverClient{
				client: dlrc,
			},
		}, nil

	} else if foundCodeSnip && !foundDepResolve {
		// create the clients, create the struct that will have all the methods but dep resolve
		cspc := pb.NewProviderCodeLocationServiceClient(conn)

		return struct {
			*grpcProvider
			*codeSnipProviderClient
		}{
			grpcProvider: &gp,
			codeSnipProviderClient: &codeSnipProviderClient{
				client: cspc,
			},
		}, nil
	} else if !foundCodeSnip && foundDepResolve {

		dlrc := pb.NewProviderDependencyLocationServiceClient(conn)

		return struct {
			*grpcProvider
			*dependencyLocationResolverClient
		}{
			grpcProvider: &gp,
			dependencyLocationResolverClient: &dependencyLocationResolverClient{
				client: dlrc,
			},
		}, nil

	} else {
		// just create grpcProvider
		return &gp, nil
	}
}

// How long NewGRPCClient waits for a provider to list its services when its
// config does not say, and how long it pauses between attempts.
var (
	servicesCheckTimeout  = 30 * time.Second
	servicesCheckInterval = 3 * time.Second
)

// startupTimeout returns how long to wait for the provider to come up.
func startupTimeout(config provider.Config) time.Duration {
	if config.StartupTimeoutSeconds > 0 {
		return time.Duration(config.StartupTimeoutSeconds) * time.Second
	}
	return servicesCheckTimeout
}

// checkServicesRunning lists the services the provider serves through gRPC
// reflection. The reflection client shares the overall timeout, so a provider
// that accepts the stream but never answers cannot block the wait.
func checkServicesRunning(conn *grpc.ClientConn, timeout time.Duration, log logr.Logger) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	refClt := reflectClient.NewClientAuto(ctx, conn)
	// Reset drains the stream before it cancels it, so cancel first. Otherwise a
	// provider that keeps the stream open after answering holds us until the
	// timeout even though the services were already found.
	defer func() {
		cancel()
		refClt.Reset()
	}()
	list := func() ([]string, error) {
		services, err := refClt.ListServices()
		if err != nil {
			// gRPC waits longer after every failed connection, up to two minutes.
			// Start over each time, so that a provider that comes up late is
			// noticed on the next check and not after the timeout.
			conn.ResetConnectBackoff()
		}
		return services, err
	}
	return waitForServices(list, timeout, servicesCheckInterval, log)
}

// waitForServices calls list until it returns at least one service, and gives
// up once timeout has passed.
func waitForServices(list func() ([]string, error), timeout, interval time.Duration, log logr.Logger) ([]string, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		services, err := list()
		if err == nil && len(services) != 0 {
			return services, nil
		}
		if err != nil {
			log.Error(err, "error for list services retrying")
		}
		wait := time.NewTimer(interval)
		select {
		case <-deadline.C:
			wait.Stop()
			return nil, fmt.Errorf("no services found after %s", timeout)
		case <-wait.C:
		}
	}
}

func (g *grpcProvider) ProviderInit(ctx context.Context, additionalConfigs []provider.InitConfig) ([]provider.InitConfig, error) {
	builtinConfs := []provider.InitConfig{}
	if additionalConfigs != nil {
		g.config.InitConfig = append(g.config.InitConfig, additionalConfigs...)
	}
	for _, c := range g.config.InitConfig {
		// Propagate top-level proxy config to each InitConfig if not already set
		if c.Proxy == nil && g.config.Proxy != nil {
			c.Proxy = g.config.Proxy
		}
		s, builtinConf, err := g.Init(ctx, g.log, c)
		if err != nil {
			g.log.Error(err, "Error inside ProviderInit, after g.Init.")
			return nil, err
		}
		g.serviceClients = append(g.serviceClients, s)
		if builtinConf.Location != "" {
			builtinConfs = append(builtinConfs, builtinConf)
		}
	}
	return builtinConfs, nil
}

func (g *grpcProvider) Capabilities() []provider.Capability {
	r, err := g.Client.Capabilities(context.TODO(), &emptypb.Empty{})
	if err != nil {
		// Handle this smarter in the future, for now log and return empty
		g.log.V(5).Error(err, "grpc unable to get info")
		return nil
	}

	c := []provider.Capability{}
	for _, x := range r.Capabilities {
		v := provider.Capability{
			Name: x.Name,
			//TemplateContext: x.TemplateContext.AsMap(),
		}
		c = append(c, v)
	}
	return c
}

func (g *grpcProvider) Init(ctx context.Context, log logr.Logger, config provider.InitConfig) (provider.ServiceClient, provider.InitConfig, error) {
	// Convert typed slices to []interface{} for protobuf compatibility
	convertedConfig := convertTypedSlices(config.ProviderSpecificConfig)
	s, err := structpb.NewStruct(convertedConfig)
	if err != nil {
		return nil, provider.InitConfig{}, err
	}

	if config.PipeName != "" {
		config.Initialized = true
	}

	g.log.Info("provider configuration", "config", config)
	var pbProxy *pb.Proxy
	if config.Proxy != nil {
		pbProxy = &pb.Proxy{
			HTTPProxy:  config.Proxy.HTTPProxy,
			HTTPSProxy: config.Proxy.HTTPSProxy,
			NoProxy:    config.Proxy.NoProxy,
		}
	}
	c := pb.Config{
		Location:               config.Location,
		DependencyPath:         config.DependencyPath,
		AnalysisMode:           string(config.AnalysisMode),
		ProviderSpecificConfig: s,
		Proxy:                  pbProxy,
		LanguageServerPipe:     config.PipeName,
		Initialized:            config.Initialized,
	}

	// Set logLevel if available in provider config
	if g.config.LogLevel != nil {
		logLevel := int32(*g.config.LogLevel)
		c.LogLevel = &logLevel
	}

	r, err := g.Client.Init(ctx, &c)

	if err != nil {
		return nil, provider.InitConfig{}, err
	}
	if !r.Successful {
		return nil, provider.InitConfig{}, fmt.Errorf("unable to init: %v", r.Error)
	}
	additionalBuiltinConfig := provider.InitConfig{}
	if r.BuiltinConfig != nil {
		additionalBuiltinConfig.Location = r.BuiltinConfig.Location
		additionalBuiltinConfig.DependencyPath = r.BuiltinConfig.DependencyPath
	}

	// For right now, the only progress reported by a init config will be the
	// provider prepare
	collector := collector.NewThrottledCollector(progress.StageProviderPrepare)
	g.progress.Subscribe(collector)
	defer g.progress.Unsubscribe(collector)
	return &grpcServiceClient{
		id:     r.Id,
		config: config,
		client: g.Client,
		log:    log.WithName("grpcServiceClient").WithValues("location", config.Location),
		// Note this is a collector
		// But we only need the reporter interface
		reporter: collector,
	}, additionalBuiltinConfig, nil
}

func (g *grpcProvider) Evaluate(ctx context.Context, cap string, conditionInfo []byte) (provider.ProviderEvaluateResponse, error) {
	g.log.Info("connection", "conn", g.conn.GetState())
	return provider.FullResponseFromServiceClients(ctx, g.serviceClients, cap, conditionInfo)
}

func (g *grpcProvider) GetDependencies(ctx context.Context) (map[uri.URI][]*provider.Dep, error) {
	return provider.FullDepsResponse(ctx, g.serviceClients)
}

func (g *grpcProvider) GetDependenciesDAG(ctx context.Context) (map[uri.URI][]provider.DepDAGItem, error) {
	return provider.FullDepDAGResponse(ctx, g.serviceClients)
}

func (g *grpcProvider) Prepare(ctx context.Context, conditionsByCap []provider.ConditionsByCap) error {
	return provider.FullPrepareResponse(ctx, g.serviceClients, conditionsByCap)
}

func (g *grpcProvider) Stop() {
	for _, c := range g.serviceClients {
		c.Stop()
	}
	g.conn.Close()
	g.cancelCmd()
}

func (g *grpcProvider) NotifyFileChanges(ctx context.Context, changes ...provider.FileChange) error {
	return provider.FullNotifyFileChangesResponse(ctx, g.serviceClients, changes...)
}

// subprocessName is the value passed to external provider binaries as --name and
// used as the Unix socket temp-file prefix (see socket.GetAddress).
//
// Order: (1) non-empty lspServerName from the first init config — matches how
// Go/Python/Node external providers select their LSP stack and keep go/python/node rules
// that expect e.g. "generic" / "pylsp"; (2) provider Config.Name when set — for
// binaries with no lspServerName (e.g. yq, or java with only block name); (3) "generic".
func subprocessName(config provider.Config) string {
	if len(config.InitConfig) > 0 {
		pc := config.InitConfig[0].ProviderSpecificConfig
		if pc != nil {
			if s, ok := pc["lspServerName"].(string); ok && s != "" {
				return s
			}
		}
	}
	if config.Name != "" {
		return config.Name
	}
	return "generic"
}

func start(ctx context.Context, config provider.Config, log logr.Logger) (*grpc.ClientConn, io.ReadCloser, error) {
	// Here the Provider will start the GRPC Server if a binary is set.
	if config.BinaryPath != "" {
		name := subprocessName(config)

		var cmd *exec.Cmd
		var connectionString string

		// Prepare common arguments
		args := []string{}

		if config.UseSocket {
			fileName, err := socket.GetAddress(name)
			if err != nil {
				return nil, nil, err
			}
			args = append(args, "--socket", fileName)
			connectionString = socket.GetConnectionString(fileName)
		} else {
			port, err := freeport.GetFreePort()
			if err != nil {
				return nil, nil, err
			}
			connectionString = fmt.Sprintf("localhost:%v", port)
			args = append(args, "--port", fmt.Sprintf("%v", port))
		}

		// Add common flags
		args = append(args, "--name", name)

		// Add logLevel if specified
		if config.LogLevel != nil {
			args = append(args, "--log-level", fmt.Sprintf("%d", *config.LogLevel))
		}

		cmd = exec.CommandContext(ctx, config.BinaryPath, args...)
		// TODO: For each output line, log that line here, allows the server's to output to the main log file. Make sure we name this correctly
		// cmd will exit with the ending of the ctx.
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}

		fmt.Printf("\ncommand: %v\n", cmd)
		if out != nil {
			go LogProviderOut(context.Background(), out, log)
		}

		err = cmd.Start()
		if err != nil {
			return nil, nil, err
		}

		conn, err := socket.ConnectGRPC(connectionString)

		if err != nil {
			log.Error(err, "did not connect")
		}
		return conn, out, nil
	}
	if config.Address != "" {
		if config.CertPath == "" {
			var conn *grpc.ClientConn
			var err error

			if config.UseSocket && (strings.HasPrefix(config.Address, "unix://") || strings.HasPrefix(config.Address, "passthrough:")) {
				// Use socket connection
				// for windows, we will use passthrough to connect to the socket
				// which is defined in the socket/pipe_windows.go file
				// Supports: unix://path (Unix) and passthrough:unix://path (Windows)
				conn, err = socket.ConnectGRPC(config.Address)
			} else {
				// Use regular HTTP connection
				conn, err = grpc.NewClient(fmt.Sprintf("%s", config.Address),
					grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(socket.MAX_MESSAGE_SIZE)),
					grpc.WithTransportCredentials(insecure.NewCredentials()),
				)
			}
			if err != nil {
				log.Error(err, "did not connect")
				return nil, nil, err
			}
			return conn, nil, nil
		}
		creds, err := credentials.NewClientTLSFromFile(config.CertPath, "")
		if err != nil {
			return nil, nil, err
		}
		if config.JWTToken == "" {
			conn, err := grpc.NewClient(fmt.Sprintf("%s", config.Address),
				grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(socket.MAX_MESSAGE_SIZE)),
				grpc.WithTransportCredentials(creds))
			if err != nil {
				log.Error(err, "did not connect")
				return nil, nil, err
			}
			return conn, nil, nil

		} else {
			i := &jwtTokeInterceptor{
				Token: config.JWTToken,
			}
			conn, err := grpc.NewClient(fmt.Sprintf("%s", config.Address),
				grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(socket.MAX_MESSAGE_SIZE)),
				grpc.WithTransportCredentials(creds), grpc.WithUnaryInterceptor(i.unaryInterceptor))
			if err != nil {
				log.Error(err, "did not connect")
				return nil, nil, err
			}
			return conn, nil, nil

		}
	}
	return nil, nil, fmt.Errorf("must set Address or Binary Path for a GRPC provider")
}

func LogProviderOut(ctx context.Context, out io.ReadCloser, log logr.Logger) {
	scan := bufio.NewScanner(out)

	for scan.Scan() {
		log.V(3).Info(scan.Text())
	}
}

type jwtTokeInterceptor struct {
	Token string
}

func (t *jwtTokeInterceptor) unaryInterceptor(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if t.Token != "" {
		opts = append(opts, grpc.PerRPCCredentials(oauth.TokenSource{
			TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: t.Token}),
		}))
	}
	err := invoker(ctx, method, req, reply, cc, opts...)
	return err
}
