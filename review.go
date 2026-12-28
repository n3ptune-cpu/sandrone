package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// This optional, separate credential is bound to the current delegation grant.
// Rotation of either credential revokes future review requests.
type reviewSettings struct {
	SHA256 string `json:"sha256"`
	DelegationSHA256 string `json:"delegation_sha256"`
}
func reviewConfig(d *delegationSettings) (*delegationSettings,error) {
	p:=filepath.Join(configDir(),"review.json")
	st,e:=os.Lstat(p)
	if e!=nil{return nil,e}
	if !st.Mode().IsRegular()||st.Mode().Perm()!=0600||st.Size()>2048{return nil,os.ErrPermission}
	b,e:=os.ReadFile(p)
	if e!=nil{return nil,e}
	var c reviewSettings
	if json.Unmarshal(b,&c)!=nil||len(c.SHA256)!=64||!same(c.DelegationSHA256,d.SHA256)||same(c.SHA256,d.SHA256){return nil,os.ErrInvalid}
	if _,e=hex.DecodeString(c.SHA256);e!=nil{return nil,os.ErrInvalid}
	return &delegationSettings{SHA256:c.SHA256,Sandbox:d.Sandbox,VM:d.VM},nil
}

type ordinaryReview struct {
	TaskID string `json:"task_id"`
	RequestID string `json:"request_id"`
	Revision int `json:"revision"`
	Approvals json.RawMessage `json:"approvals"`
	Fingerprint string `json:"fingerprint"`
}

func reviewCandidate(raw []byte, id string)(ordinaryReview,error){
	var out ordinaryReview
	var v struct {
		TaskID string `json:"task_id"`
		Status string `json:"status"`
		Revision *int `json:"revision"`
		Checkpoint *struct{
			ApproveTools *bool `json:"approve_tools"`
			RequireReapproval *bool `json:"require_reapproval"`
			Recovery json.RawMessage `json:"recovery"`
		} `json:"checkpoint"`
		Requests []struct{
			ID string `json:"id"`
			Kind string `json:"kind"`
			Status string `json:"status"`
			Payload struct {
				Approvals json.RawMessage `json:"approvals"`
			} `json:"payload"`
		} `json:"requests"`
	}
	if !delegatedID.MatchString(id)||json.Unmarshal(raw,&v)!=nil||v.TaskID!=id||v.Status!="awaiting_input"||v.Revision==nil||*v.Revision<0||v.Checkpoint==nil{
		return out,errors.New("No reviewable delegated request")
	}
	c:=v.Checkpoint
	if c.ApproveTools==nil||*c.ApproveTools||c.RequireReapproval==nil||*c.RequireReapproval||string(c.Recovery)!="null"{
		return out,errors.New("Recovery or unknown approval policy; review in Sandrone")
	}
	count:=0
	for _,r:=range v.Requests{
		if r.Status!="pending"{continue}
		count++
		if r.Kind!="input"||!idPattern.MatchString(r.ID)||strings.HasPrefix(r.ID,"recovery-")||len(r.Payload.Approvals)>8192{
			return out,errors.New("Protected or unsupported request; review in Sandrone")
		}
		var approvals []struct{
			Tool string `json:"tool"`
			Args map[string]json.RawMessage `json:"args"`
		}
		if json.Unmarshal(r.Payload.Approvals,&approvals)!=nil||len(approvals)==0||len(approvals)>8{
			return out,errors.New("Agent input or oversized approval; review in Sandrone")
		}
		for _,a:=range approvals{
			// Artifact publication, external MCP tools and unknown tools are never reviewed here.
			switch a.Tool{case "computer_action","computer_observation","browser","terminal":default:return out,errors.New("Protected or unsupported tool; review in Sandrone")}
			if a.Args==nil{return out,errors.New("Invalid approval arguments")}
		}
		out=ordinaryReview{TaskID:id,RequestID:r.ID,Revision:*v.Revision,Approvals:r.Payload.Approvals}
	}
	if count!=1{return ordinaryReview{},errors.New("Exactly one pending ordinary approval is required")}
	b,e:=json.Marshal(out)
	if e!=nil{return ordinaryReview{},e}
	h:=sha256.Sum256(b)
	out.Fingerprint=hex.EncodeToString(h[:])
	return out,nil
}

func reviewHandler(w http.ResponseWriter,r *http.Request){
	d,e:=delegationConfig()
	if e!=nil{fail(w,401,"Review disabled or invalid credential");return}
	c,e:=reviewConfig(d)
	if e!=nil||!delegationAuthorized(r,c){fail(w,401,"Review disabled or invalid credential");return}
	if r.Method!="GET"&&r.Method!="POST"{fail(w,405,"Method not allowed");return}
	id:=r.URL.Query().Get("id")
	if !delegatedID.MatchString(id){fail(w,400,"Invalid delegated task ID");return}
	var a struct{
		Fingerprint string `json:"fingerprint"`
		Decision string `json:"decision"`
	}
	if r.Method=="POST"{
		r.Body=http.MaxBytesReader(w,r.Body,1024)
		dec:=json.NewDecoder(r.Body);dec.DisallowUnknownFields()
		if dec.Decode(&a)!=nil||dec.Decode(new(any))!=io.EOF||len(a.Fingerprint)!=64||(a.Decision!="approve"&&a.Decision!="deny"){
			fail(w,400,"Invalid review decision");return
		}
		if _,e=hex.DecodeString(a.Fingerprint);e!=nil{fail(w,400,"Invalid fingerprint");return}
	}
	if !lock(r.Context()){return};defer func(){<-gate}()
	ctx,cancel:=context.WithTimeout(context.WithoutCancel(r.Context()),180*time.Second);defer cancel()
	latest,e:=delegationConfig()
	if e!=nil||*latest!=*d{fail(w,401,"Delegation changed");return}
	review,e:=reviewConfig(latest)
	if e!=nil||*review!=*c||!delegationAuthorized(r,review){fail(w,401,"Review credential changed");return}
	pair:=workspacePair{d.Sandbox,d.VM}
	if !checkPair(ctx,pair){fail(w,409,"Delegated workspace binding unavailable");return}
	raw,e:=runFor(ctx,pair.Sandbox,"result","--task-id",id)
	if e!=nil{fail(w,502,"Cannot inspect delegated task");return}
	pending,e:=reviewCandidate(raw,id)
	if e!=nil{fail(w,409,e.Error());return}
	if r.Method=="GET"{
		writeJSON(w,200,map[string]any{"review":pending,"sandbox":pair.Sandbox,"vm":pair.VM,"task_url":delegatedLink(pair,id)});return
	}
	if !same(a.Fingerprint,pending.Fingerprint){fail(w,409,"Task changed since review; request a fresh confirmation");return}
	_,e=runFor(ctx,pair.Sandbox,"respond","--task-id",id,"--request-id",pending.RequestID,"--decision",a.Decision)
	if e!=nil{fail(w,502,"Response outcome unconfirmed; inspect Sandrone before retrying");return}
	_,e=runFor(ctx,pair.Sandbox,"start","--task-id",id)
	if e!=nil{writeJSON(w,502,map[string]any{"response_recorded":true,"task_url":delegatedLink(pair,id),"error":"Response recorded; resume not confirmed. Inspect Sandrone."});return}
	writeJSON(w,200,map[string]any{"response_recorded":true,"resume_accepted":true,"task_url":delegatedLink(pair,id),"task_id":id})
}
