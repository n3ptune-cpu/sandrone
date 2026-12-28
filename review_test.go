package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const reviewTask = "delegate-0123456789abcdef0123456789abcdef"

func reviewFixture(tool string, revision int, recovery bool) []byte {
	p:=map[string]any{"task_id":reviewTask,"status":"awaiting_input","revision":revision,
		"checkpoint":map[string]any{"approve_tools":false,"require_reapproval":recovery,"recovery":nil},
		"requests":[]any{map[string]any{"id":"approve-1","kind":"input","status":"pending","payload":map[string]any{"approvals":[]any{map[string]any{"tool":tool,"args":map[string]any{"command":"hostname"}}}}}}}
	b,_:=json.Marshal(p);return b
}
func TestReviewCandidate(t *testing.T) {
	a,e:=reviewCandidate(reviewFixture("terminal",10,false),reviewTask)
	if e!=nil||a.RequestID!="approve-1"||len(a.Fingerprint)!=64{t.Fatal(a,e)}
	b,e:=reviewCandidate(reviewFixture("terminal",11,false),reviewTask)
	if e!=nil||a.Fingerprint==b.Fingerprint{t.Fatal("revision not bound")}
	for _,p:=range [][]byte{reviewFixture("transfer_artifact",10,false),reviewFixture("terminal",10,true),reviewFixture("unknown",10,false),[]byte("{}")}{
		if _,e:=reviewCandidate(p,reviewTask);e==nil{t.Fatal("protected review allowed")}
	}
}
func TestReviewEndpoint(t *testing.T){
	mockTargets(t)
	dir:=configDir()
	delegation:=strings.Repeat("a",64)
	token:=strings.Repeat("b",64)
	hash:=func(s string)string{h:=sha256.Sum256([]byte(s));return hex.EncodeToString(h[:])}
	for name,v:=range map[string]any{
		"delegation.json":delegationSettings{SHA256:hash(delegation),Sandbox:target,VM:primaryVM},
		"review.json":reviewSettings{SHA256:hash(token),DelegationSHA256:hash(delegation)},
	}{
		b,_:=json.Marshal(v);if e:=os.WriteFile(filepath.Join(dir,name),b,0600);e!=nil{t.Fatal(e)}
	}
	script,e:=os.ReadFile(cliPath);if e!=nil{t.Fatal(e)}
	script=bytes.Replace(script,[]byte(" *) exit 2 ;;"),[]byte(" 'task result desktop --task-id delegate-0123456789abcdef0123456789abcdef') cat \"$TARGET_MOCK_DIR/review-state\" ;;\n 'task respond desktop --task-id delegate-0123456789abcdef0123456789abcdef --request-id approve-1 --decision approve') printf 'Responded' ;;\n 'task start desktop --task-id delegate-0123456789abcdef0123456789abcdef') printf 'Started' ;;\n *) exit 2 ;;"),1)
	if e=os.WriteFile(cliPath,script,0700);e!=nil{t.Fatal(e)}
	if e=os.WriteFile(filepath.Join(dir,"review-state"),reviewFixture("terminal",10,false),0600);e!=nil{t.Fatal(e)}
	request:=func(method,tok,body string)*httptest.ResponseRecorder{
		r:=trustedRequest(method,"/integration/v1/review?id="+reviewTask,bytes.NewReader([]byte(body)))
		if tok!=""{r.Header.Set("Authorization","Bearer "+tok)}
		w:=httptest.NewRecorder();serve(w,r);return w
	}
	for _,tok:=range []string{"",delegation}{if w:=request("GET",tok,"");w.Code!=401{t.Fatal(w.Code)}}
	w:=request("GET",token,"");if w.Code!=200{t.Fatal(w.Code,w.Body.String())}
	var reply struct{Review ordinaryReview}
	if json.Unmarshal(w.Body.Bytes(),&reply)!=nil||reply.Review.Fingerprint==""{t.Fatal(w.Body.String())}
	body,_:=json.Marshal(map[string]string{"decision":"approve","fingerprint":reply.Review.Fingerprint})
	if e=os.WriteFile(filepath.Join(dir,"review-state"),reviewFixture("terminal",11,false),0600);e!=nil{t.Fatal(e)}
	if w=request("POST",token,string(body));w.Code!=409{t.Fatal("stale",w.Code,w.Body.String())}
	if e=os.WriteFile(filepath.Join(dir,"review-state"),reviewFixture("terminal",10,false),0600);e!=nil{t.Fatal(e)}
	if w=request("POST",token,string(body));w.Code!=200{t.Fatal(w.Code,w.Body.String())}
	calls,_:=os.ReadFile(filepath.Join(dir,"args"))
	if strings.Count(string(calls),"task respond")!=1||strings.Count(string(calls),"task start")!=1||strings.Contains(string(calls),"approve-tools"){t.Fatal(string(calls))}
	if e=os.Remove(filepath.Join(dir,"review.json"));e!=nil{t.Fatal(e)}
	if w=request("GET",token,"");w.Code!=401{t.Fatal("revocation",w.Code)}
}
