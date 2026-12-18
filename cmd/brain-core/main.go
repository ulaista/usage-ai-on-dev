package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ulaista/usage-ai-on-dev/internal/autotune"
	"github.com/ulaista/usage-ai-on-dev/internal/config"
	contextpkg "github.com/ulaista/usage-ai-on-dev/internal/context"
	"github.com/ulaista/usage-ai-on-dev/internal/core"
	"github.com/ulaista/usage-ai-on-dev/internal/developerflow"
	"github.com/ulaista/usage-ai-on-dev/internal/domain"
	"github.com/ulaista/usage-ai-on-dev/internal/hardware"
	"github.com/ulaista/usage-ai-on-dev/internal/localworker"
	"github.com/ulaista/usage-ai-on-dev/internal/mcpserver"
	"github.com/ulaista/usage-ai-on-dev/internal/projectmode"
	"github.com/ulaista/usage-ai-on-dev/internal/repomap"
	"github.com/ulaista/usage-ai-on-dev/internal/verification"
)

func usage(){fmt.Fprintln(os.Stderr,"usage: brain-core [--root PATH] <init|status|project-detect|project-begin|project-impact|developer-flow|developer-run|hardware|hardware-accept|hardware-reset|autotune|autotune-show|autotune-accept|context|context-delta|repo-map|local-run|economy|mcp|semantic-find|telemetry|agents>")}
func printJSON(v any){data,_:=json.MarshalIndent(v,"","  ");fmt.Println(string(data))}

func main(){
	root:=flag.String("root",".","project root");flag.Parse();if flag.NArg()<1{usage();os.Exit(2)};if flag.Arg(0)=="agents"{os.Exit(runAgents(flag.Args()[1:],os.Stdout,os.Stderr))};if flag.Arg(0)=="telemetry"{rootSet:=false;flag.Visit(func(f *flag.Flag){if f.Name=="root"{rootSet=true}});os.Exit(runTelemetry(flag.Args()[1:],*root,rootSet,os.Stdin,os.Stdout,os.Stderr))};abs,err:=filepath.Abs(*root);if err!=nil{log.Fatal(err)};cfg,err:=config.Load(abs);if err!=nil{log.Fatal(err)};ctx:=context.Background()
	switch flag.Arg(0){
	case "hardware","hardware-accept","hardware-reset","autotune","autotune-show","autotune-accept","local-run":
		if !cfg.LocalModelsEnabled{log.Fatalf("%s: %s",flag.Arg(0),config.LocalModelsDisabledMessage)}
	}
	switch flag.Arg(0){
	case "init":
		if err:=cfg.Save();err!=nil{log.Fatal(err)};svc,err:=core.Open(ctx,cfg,false);if err!=nil{log.Fatal(err)};defer svc.Close();project,_:=(projectmode.Engine{Root:cfg.Root,StateDir:cfg.StateDir}).Detect(ctx);out:=map[string]any{"state_dir":cfg.StateDir,"database":cfg.DatabasePath,"semantic_provider":cfg.SemanticProvider,"local_models_enabled":cfg.LocalModelsEnabled,"project":project};if cfg.LocalModelsEnabled{view,_:=hardware.Review(ctx,cfg.StateDir);out["hardware"]=view};printJSON(out)
	case "status":
		svc,err:=core.Open(ctx,cfg,false);if err!=nil{log.Fatal(err)};defer svc.Close();status,err:=svc.Status(ctx);if err!=nil{log.Fatal(err)};if cfg.LocalModelsEnabled{if view,err:=hardware.Review(ctx,cfg.StateDir);err==nil{status["hardware_policy"]=view};if report,err:=autotune.LoadReport(autotune.ReportPath(cfg.StateDir));err==nil{status["autotune_recommendation"]=report.Recommendation}};if eco,err:=svc.Store.EconomySummary(ctx);err==nil{status["token_economy"]=eco};if project,err:=(projectmode.Engine{Root:cfg.Root,StateDir:cfg.StateDir}).Detect(ctx);err==nil{status["project"]=project};printJSON(status)
	case "project-detect":
		project,err:=(projectmode.Engine{Root:cfg.Root,StateDir:cfg.StateDir}).Detect(ctx);if err!=nil{log.Fatal(err)};printJSON(project)
	case "project-begin":
		if flag.NArg()<3{log.Fatal("project-begin requires session-id and task")};baseline,err:=(projectmode.Engine{Root:cfg.Root,StateDir:cfg.StateDir}).Begin(ctx,flag.Arg(1),flag.Arg(2));if err!=nil{log.Fatal(err)};printJSON(baseline)
	case "project-impact":
		if flag.NArg()<2{log.Fatal("project-impact requires session-id")};impact,err:=(projectmode.Engine{Root:cfg.Root,StateDir:cfg.StateDir}).Impact(ctx,flag.Arg(1));if err!=nil{log.Fatal(err)};printJSON(impact)
	case "developer-flow","developer-run":
		full,flowArgs:=false,[]string{};for _,a:=range flag.Args()[1:]{switch{case (a=="--full"||a=="-full")&&flag.Arg(0)=="developer-flow":full=true;case strings.HasPrefix(a,"-")&&len(flowArgs)<2:log.Fatalf("%s: unknown flag %s (developer-flow accepts --full)",flag.Arg(0),a);default:flowArgs=append(flowArgs,a)}};if len(flowArgs)<2{log.Fatalf("%s requires session-id and task",flag.Arg(0))};sessionID,task:=flowArgs[0],strings.Join(flowArgs[1:]," ");svc,err:=core.Open(ctx,cfg,true);if err!=nil{log.Fatal(err)};defer svc.Close();engine:=developerflow.Engine{Service:svc};if flag.Arg(0)=="developer-flow"{plan,err:=engine.Prepare(ctx,sessionID,task);if err!=nil{log.Fatal(err)};if full{printJSON(plan)}else{printJSON(plan.Summary())}}else{result,err:=engine.Run(ctx,sessionID,task);if err!=nil{log.Fatal(err)};printJSON(result)}
	case "hardware":
		view,err:=hardware.Review(ctx,cfg.StateDir);if err!=nil{log.Fatal(err)};printJSON(view)
	case "hardware-accept":
		view,err:=hardware.Review(ctx,cfg.StateDir);if err!=nil{log.Fatal(err)};var override hardware.Limits;if flag.NArg()>1{if err:=json.Unmarshal([]byte(flag.Arg(1)),&override);err!=nil{log.Fatalf("invalid override JSON: %v",err)}};policy:=hardware.AcceptPolicy(view.Snapshot,override);if err:=hardware.SavePolicy(hardware.PolicyPath(cfg.StateDir),policy);err!=nil{log.Fatal(err)};printJSON(hardware.BuildView(view.Snapshot,policy))
	case "hardware-reset":
		if err:=hardware.ResetPolicy(hardware.PolicyPath(cfg.StateDir));err!=nil{log.Fatal(err)};view,err:=hardware.Review(ctx,cfg.StateDir);if err!=nil{log.Fatal(err)};printJSON(view)
	case "autotune":
		var models []string;if flag.NArg()>1&&strings.TrimSpace(flag.Arg(1))!=""{for _,name:=range strings.Split(flag.Arg(1),","){if v:=strings.TrimSpace(name);v!=""{models=append(models,v)}}};svc,err:=core.Open(ctx,cfg,false);if err!=nil{log.Fatal(err)};defer svc.Close();runner:=autotune.Runner{OllamaURL:cfg.OllamaURL,StateDir:cfg.StateDir};cached,err:=runner.RunCached(ctx,autotune.Options{Models:models,MaxModels:4,OutputTokens:64},false);if err!=nil{log.Fatal(err)};report:=cached.Report;if cached.Hit{in,out:=autotune.ReportTokenCost(report);_ = svc.Store.RecordSaving(ctx,domain.CacheSaving{Kind:"autotune",Key:cached.Key,SavedInputTokens:in,SavedOutputTokens:out,CreatedAt:time.Now().UTC()})};if err:=autotune.SaveReport(autotune.ReportPath(cfg.StateDir),report);err!=nil{log.Fatal(err)};printJSON(map[string]any{"cache_hit":cached.Hit,"applied":false,"requires_user_acceptance":report.Recommendation.PreferredModel!="","report":report})
	case "autotune-show":
		report,err:=autotune.LoadReport(autotune.ReportPath(cfg.StateDir));if err!=nil{log.Fatal(err)};printJSON(report)
	case "autotune-accept":
		report,err:=autotune.LoadReport(autotune.ReportPath(cfg.StateDir));if err!=nil{log.Fatal(err)};view,err:=hardware.Review(ctx,cfg.StateDir);if err!=nil{log.Fatal(err)};if err:=autotune.ValidateReportForHardware(report,view.Snapshot.Inventory.HardwareID);err!=nil{log.Fatal(err)};override:=report.Recommendation.PolicyOverride;if flag.NArg()>1{var userOverride hardware.Limits;if err:=json.Unmarshal([]byte(flag.Arg(1)),&userOverride);err!=nil{log.Fatalf("invalid override JSON: %v",err)};override=hardware.ApplyOverride(override,userOverride)};policy:=hardware.AcceptPolicy(view.Snapshot,override);if err:=hardware.SavePolicy(hardware.PolicyPath(cfg.StateDir),policy);err!=nil{log.Fatal(err)};printJSON(map[string]any{"applied":true,"source":"autotune","hardware_policy":hardware.BuildView(view.Snapshot,policy),"recommendation":report.Recommendation})
	case "context":
		cfs:=flag.NewFlagSet("context",flag.ExitOnError);maxTokens:=cfs.Int("max-tokens",0,"context budget in tokens");role:=cfs.String("role","","calling role: use the role budget (role_context_tokens)");_ = cfs.Parse(flag.Args()[1:]);if cfs.NArg()<1{log.Fatal("usage: brain-core context [--max-tokens N] [--role NAME] <task>")};svc,err:=core.Open(ctx,cfg,true);if err!=nil{log.Fatal(err)};defer svc.Close();cached,err:=(contextpkg.Compiler{Service:svc}).CompileCached(ctx,strings.Join(cfs.Args()," "),cfg.ContextBudget(*maxTokens,*role));if err!=nil{log.Fatal(err)};if cached.Hit{fmt.Fprintf(os.Stderr,"Project Brain: reused context cache %s\n",cached.Key[:12])};fmt.Print(cached.Packet.RenderMarkdown())
	case "context-delta":
		if flag.NArg()<3{log.Fatal("context-delta requires session-id and task")};svc,err:=core.Open(ctx,cfg,true);if err!=nil{log.Fatal(err)};defer svc.Close();delta,err:=(contextpkg.Compiler{Service:svc}).CompileDelta(ctx,flag.Arg(1),flag.Arg(2),cfg.TargetContext);if err!=nil{log.Fatal(err)};fmt.Print(delta.RenderMarkdown())
	case "repo-map":
		if flag.NArg()<2{log.Fatal("repo-map requires a task")};result,err:=(repomap.Builder{Root:cfg.Root,CachePath:filepath.Join(cfg.StateDir,"cache","repomap.json"),MaxFiles:cfg.RepoMapMaxFiles}).Build(ctx,repomap.Request{Task:flag.Arg(1),TokenBudget:cfg.RepoMapTokens});if err!=nil{log.Fatal(err)};fmt.Print(result.RenderMarkdown())
	case "local-run":
		if flag.NArg()<2{log.Fatal("local-run requires a task")};svc,err:=core.Open(ctx,cfg,true);if err!=nil{log.Fatal(err)};defer svc.Close();task:=flag.Arg(1);sessionID:=fmt.Sprintf("local-%d",time.Now().UnixNano());plan,err:=(developerflow.Engine{Service:svc}).Prepare(ctx,sessionID,task);if err!=nil{log.Fatal(err)};view,err:=hardware.Review(ctx,cfg.StateDir);if err!=nil{log.Fatal(err)};packet:=plan.Context.Packet;model:=cfg.LocalModel;if view.Effective.PreferredModel!=""{model=view.Effective.PreferredModel};worker:=localworker.Worker{Model:model,OllamaURL:cfg.OllamaURL,StateDir:cfg.StateDir,Store:svc.Store,Limits:&view.Effective};result,err:=worker.Run(ctx,localworker.Request{Task:task,TaskType:plan.Baseline.TaskKind,Context:packet.RenderMarkdown(),ContextTokens:packet.EstimatedTokens,ProjectMode:plan.Project.Mode,DiscoveryReady:plan.Impact.DiscoveryReady,SessionID:sessionID});if err!=nil{log.Fatal(err)};capsule:=verification.Build(verification.BuildRequest{Task:task,StateID:plan.Context.StateID,ContextKey:plan.Context.Key,Packet:packet,Result:result,MaxTokens:2500});if !result.FallbackRequired&&capsule.EstimatedTokenSaving>0{_ = svc.Store.RecordSaving(ctx,domain.CacheSaving{Kind:"verification",Key:capsule.Fingerprint(),SavedInputTokens:capsule.EstimatedTokenSaving,CreatedAt:time.Now().UTC()})};printJSON(map[string]any{"developer_flow":plan,"hardware_policy":view,"result":result,"verification_capsule":capsule,"verification_markdown":capsule.RenderMarkdown()})
	case "economy":
		svc,err:=core.Open(ctx,cfg,false);if err!=nil{log.Fatal(err)};defer svc.Close();stats,err:=svc.Store.EconomySummary(ctx);if err!=nil{log.Fatal(err)};printJSON(stats)
	case "semantic-find":
		if flag.NArg()<2{log.Fatal("semantic-find requires a symbol pattern")};svc,err:=core.Open(ctx,cfg,true);if err!=nil{log.Fatal(err)};defer svc.Close();if svc.Semantic==nil{log.Fatalf("semantic provider is disabled (semantic_provider=%q)",cfg.SemanticProvider)};result,err:=svc.Semantic.FindSymbol(ctx,domain.SymbolQuery{Pattern:flag.Arg(1),Depth:1});if err!=nil{log.Fatal(err)};printJSON(result)
	case "mcp":
		svc,err:=core.Open(ctx,cfg,true);if err!=nil{log.Fatal(err)};defer svc.Close();server:=mcpserver.NewDeveloper(svc);if err:=server.Run(ctx,&mcp.StdioTransport{});err!=nil{log.Fatal(err)}
	default:usage();os.Exit(2)
	}
}
