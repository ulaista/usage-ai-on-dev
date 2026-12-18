package developerflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	contextpkg "github.com/ulaista/usage-ai-on-dev/internal/context"
	"github.com/ulaista/usage-ai-on-dev/internal/core"
	"github.com/ulaista/usage-ai-on-dev/internal/domain"
	"github.com/ulaista/usage-ai-on-dev/internal/semantic"
	"github.com/ulaista/usage-ai-on-dev/internal/hardware"
	"github.com/ulaista/usage-ai-on-dev/internal/localworker"
	"github.com/ulaista/usage-ai-on-dev/internal/projectmode"
	"github.com/ulaista/usage-ai-on-dev/internal/router"
	"github.com/ulaista/usage-ai-on-dev/internal/verification"
)

type SemanticEvidence struct { Query string `json:"query"`; Result domain.SemanticResult `json:"result"` }

type Plan struct {
	SessionID            string                  `json:"session_id"`
	Task                 string                  `json:"task"`
	Project              projectmode.Project     `json:"project"`
	Baseline             projectmode.Baseline    `json:"baseline"`
	Impact               projectmode.Impact      `json:"impact"`
	Semantic             []SemanticEvidence      `json:"semantic_evidence,omitempty"`
	Context              contextpkg.CachedPacket `json:"context"`
	ContextBudget        int                     `json:"context_budget_tokens"`
	Route                router.Decision         `json:"route"`
	MechanicalOperations int                     `json:"mechanical_operations"`
	MechanicalSteps      []string                `json:"mechanical_steps"`
	PlannedLocalAICalls  int                     `json:"planned_local_ai_calls"`
	PlannedStrongAICalls int                     `json:"planned_strong_ai_calls"`
	PreserveUserDirty    bool                    `json:"preserve_user_dirty"`
	Warnings             []string                `json:"warnings,omitempty"`
}

type RunResult struct {
	Plan                 Plan                  `json:"plan"`
	LocalResult          *localworker.Result   `json:"local_result,omitempty"`
	VerificationCapsule  *verification.Capsule `json:"verification_capsule,omitempty"`
	VerificationMarkdown string                `json:"verification_markdown,omitempty"`
	StrongOwnership      bool                  `json:"strong_ownership_required"`
	NoAI                 bool                  `json:"no_ai"`
}

type Engine struct {
	Service *core.Service
	// ContextBudget overrides the context budget (e.g. the role budget);
	// 0 keeps the configured target (or the hardware soft limit).
	ContextBudget int
}

func (e Engine) Prepare(ctx context.Context, sessionID, task string) (Plan, error) {
	if e.Service == nil { return Plan{}, fmt.Errorf("service is required") }
	if strings.TrimSpace(task)=="" { return Plan{}, fmt.Errorf("task is required") }
	if strings.TrimSpace(sessionID)=="" { return Plan{}, fmt.Errorf("session_id is required") }
	steps:=[]string{"project_detect","baseline_capture_or_reuse","ownership_snapshot","impact_rank","related_tests_and_config","git_history","bugfix_regression_window","discovery_contract"}
	pm:=projectmode.Engine{Root:e.Service.Config.Root,StateDir:e.Service.Config.StateDir}
	baseline,err:=pm.Begin(ctx,sessionID,task);if err!=nil{return Plan{},err}
	impact,err:=pm.Impact(ctx,sessionID);if err!=nil{return Plan{},err}
	// The task text alone already tells a small task: it gets the small role
	// budget and skips the semantic lookups (the diff refines the tier later).
	textTier,_,_:=router.TaskTier(task,router.Classify(task,baseline.TaskKind),router.TierInput{})
	small:=textTier==router.TierS
	semanticEvidence:=[]SemanticEvidence{}
	if small{steps=append(steps,"tier_s_skip_semantic")}
	if baseline.Project.Mode=="existing"&&e.Service.Semantic!=nil&&!small{
		for _,term:=range semanticTerms(task,4){
			result,findErr:=e.Service.Semantic.FindSymbol(ctx,domain.SymbolQuery{Pattern:term,Depth:1})
			steps=append(steps,"semantic_find:"+term)
			if errors.Is(findErr,semantic.ErrUnavailable){steps=append(steps,"semantic_unavailable");break}
			if findErr==nil&&strings.TrimSpace(result.Raw)!=""{semanticEvidence=append(semanticEvidence,SemanticEvidence{Query:term,Result:result})}
		}
	}
	localEnabled:=e.Service.Config.LocalModelsEnabled
	contextBudget:=e.Service.Config.TargetContext;model:=""
	if localEnabled{
		view,err:=hardware.Review(ctx,e.Service.Config.StateDir);if err!=nil{return Plan{},err};steps=append(steps,"hardware_policy_review")
		contextBudget=view.Effective.SoftContextTokens;model=e.Service.Config.LocalModel;if view.Effective.PreferredModel!=""{model=view.Effective.PreferredModel}
	}
	if e.ContextBudget>0{contextBudget=e.ContextBudget}else if small&&e.Service.Config.RoleContextTokens>0&&e.Service.Config.RoleContextTokens<contextBudget{contextBudget=e.Service.Config.RoleContextTokens}
	compiled,err:=(contextpkg.Compiler{Service:e.Service}).CompileCached(ctx,task,contextBudget);if err!=nil{return Plan{},err};if compiled.Hit{steps=append(steps,"context_cache_reuse")}else{steps=append(steps,"context_compile")}
	// At task start the session has usually changed nothing yet: the review level
	// then comes from risk alone, and brain_route(task, session_id) after the
	// change measures this session's own diff.
	reviewDiff:=MeasureReviewDiff(ctx,e.Service.Config.Root,&impact.Ownership);if len(reviewDiff.Files)==0{reviewDiff.Known=false}
	route,err:=(router.Router{Stats:e.Service.Store,DisableLocal:!localEnabled}).Decide(ctx,router.Request{Task:task,TaskType:baseline.TaskKind,Model:model,ContextTokens:compiled.Packet.EstimatedTokens,ProjectMode:baseline.Project.Mode,DiscoveryReady:impact.DiscoveryReady,DiffKnown:reviewDiff.Known,DiffLines:reviewDiff.Lines,ChangedFiles:reviewDiff.Files});if err!=nil{return Plan{},err};steps=append(steps,"adaptive_route")
	local,strong:=plannedAI(route);warnings:=[]string{}
	if len(baseline.UserDirty)>0{warnings=append(warnings,"pre-existing developer changes are protected as USER_DIRTY and must not be reverted or overwritten implicitly")}
	if len(impact.Ownership.Conflicts)>0{warnings=append(warnings,"files changed after baseline overlap USER_DIRTY; require explicit conflict-aware review before applying edits")}
	if baseline.Project.Mode=="existing"&&len(semanticEvidence)==0&&!small{warnings=append(warnings,"semantic evidence is unavailable or empty; continue with repo-map/context evidence and require stronger verification for broad changes")}
	return Plan{SessionID:sessionID,Task:task,Project:baseline.Project,Baseline:baseline,Impact:impact,Semantic:semanticEvidence,Context:compiled,ContextBudget:contextBudget,Route:route,MechanicalOperations:len(steps),MechanicalSteps:steps,PlannedLocalAICalls:local,PlannedStrongAICalls:strong,PreserveUserDirty:true,Warnings:warnings},nil
}

func (e Engine) Run(ctx context.Context, sessionID, task string) (RunResult, error) {
	plan,err:=e.Prepare(ctx,sessionID,task);if err!=nil{return RunResult{},err}
	out:=RunResult{Plan:plan,StrongOwnership:plan.Route.Route=="strong",NoAI:plan.Route.NoAI||plan.Route.Route=="mechanical"}
	if out.StrongOwnership||out.NoAI{return out,nil}
	if !e.Service.Config.LocalModelsEnabled{out.StrongOwnership=true;return out,nil}
	if plan.Project.Mode=="existing"&&!plan.Impact.DiscoveryReady{return RunResult{},fmt.Errorf("existing project discovery contract is not ready")}
	if len(plan.Impact.Ownership.Conflicts)>0{out.StrongOwnership=true;out.Plan.Warnings=append(out.Plan.Warnings,"local execution suppressed because USER_DIRTY overlap changed after baseline");return out,nil}
	view,err:=hardware.Review(ctx,e.Service.Config.StateDir);if err!=nil{return RunResult{},err}
	model:=e.Service.Config.LocalModel;if view.Effective.PreferredModel!=""{model=view.Effective.PreferredModel}
	worker:=localworker.Worker{Model:model,OllamaURL:e.Service.Config.OllamaURL,Root:e.Service.Config.Root,StateDir:e.Service.Config.StateDir,Store:e.Service.Store,Limits:&view.Effective}
	workerContext:=plan.Context.Packet.RenderMarkdown();workerTokens:=plan.Context.Packet.EstimatedTokens
	if plan.Project.Mode=="existing"{recovery:=renderBrownfieldEvidence(plan.Impact);workerContext+="\n\n"+recovery;workerTokens+=estimateTokens(recovery)}
	result,err:=worker.Run(ctx,localworker.Request{Task:task,TaskType:plan.Route.TaskType,Context:workerContext,ContextTokens:workerTokens,ProjectMode:plan.Project.Mode,DiscoveryReady:plan.Impact.DiscoveryReady,SessionID:sessionID});if err!=nil{return RunResult{},err}
	out.LocalResult=&result;out.StrongOwnership=result.FallbackRequired&&result.RouteDecision.Route=="strong"
	capsule:=verification.Build(verification.BuildRequest{Task:task,StateID:plan.Context.StateID,ContextKey:plan.Context.Key,Packet:plan.Context.Packet,Result:result,MaxTokens:2500});out.VerificationCapsule=&capsule;out.VerificationMarkdown=capsule.RenderMarkdown()
	if !result.FallbackRequired&&capsule.EstimatedTokenSaving>0{_=e.Service.Store.RecordSaving(ctx,domain.CacheSaving{Kind:"verification",Key:capsule.Fingerprint(),SavedInputTokens:capsule.EstimatedTokenSaving,CreatedAt:time.Now().UTC()})}
	return out,nil
}

func renderBrownfieldEvidence(i projectmode.Impact) string {
	payload:=struct{ProjectMode string `json:"project_mode"`;TaskKind string `json:"task_kind"`;AffectedFiles []string `json:"affected_files,omitempty"`;RelatedTests []string `json:"related_tests,omitempty"`;RelatedConfig []string `json:"related_config,omitempty"`;UserDirty []string `json:"user_dirty,omitempty"`;BrainDelta []string `json:"brain_delta,omitempty"`;OwnershipConflicts []string `json:"ownership_conflicts,omitempty"`;RegressionWindow []string `json:"regression_window,omitempty"`;RecentHistory []string `json:"recent_history,omitempty"`;DiscoveryReady bool `json:"discovery_ready"`}{i.ProjectMode,i.TaskKind,i.AffectedFiles,i.RelatedTests,i.RelatedConfig,i.Ownership.UserDirty,i.Ownership.BrainDelta,i.Ownership.Conflicts,i.RegressionWindow,i.RecentHistory,i.DiscoveryReady}
	data,_:=json.Marshal(payload);return "BROWNFIELD RECOVERY EVIDENCE (mechanical, authoritative; preserve USER_DIRTY):\n"+string(data)
}
func estimateTokens(s string) int { if s==""{return 0};return (len(s)+3)/4 }
func plannedAI(d router.Decision)(int,int){switch d.Route{case "mechanical":return 0,0;case "local":return 1,0;case "local-verify":return 1,1;default:return 0,1}}
func semanticTerms(task string,limit int)[]string{stop:=map[string]bool{"the":true,"and":true,"for":true,"with":true,"add":true,"fix":true,"bug":true,"this":true,"that":true,"нужно":true,"сделать":true,"добавить":true,"починить":true,"фикс":true,"проект":true};seen:=map[string]bool{};out:=[]string{};for _,term:=range strings.FieldsFunc(strings.ToLower(task),func(r rune)bool{return !(r>='a'&&r<='z'||r>='0'&&r<='9'||r>='а'&&r<='я')}){if len([]rune(term))<3||stop[term]||seen[term]{continue};seen[term]=true;out=append(out,term);if len(out)>=limit{break}};return out}
