"""Opt-in, guest-only Mac sweep of currently reachable filters and detail actions."""
from pathlib import Path
import subprocess, json, os, tempfile
root=Path(__file__).resolve().parents[3]
d=root/'build.noindex/field/qa'
src=root/'internal/core/page_probe_test.go'
over=json.loads((d/'overlay.json').read_text())['Replace']
rt=Path(next(v for v in over.values() if v.endswith('/rt.go')))
(d/'route_http.go').write_text(rt.read_text().replace('FieldCount.Add(1)','''if mark,ok:=req.Context().Value(FieldKey{}).(*FieldMark);ok {
    mark.Count.Add(1)
    switch mark.Phase{
    case "offline":return nil,errors.New("isolated offline")
    case "weak":select { case <-time.After(500*time.Millisecond):case <-req.Context().Done():return nil,req.Context().Err() }
    }
 }
 FieldCount.Add(1)''')+'''
type FieldKey struct{}
type FieldMark struct{ Count atomic.Int64;Phase string }
''')
s=src.read_text().replace('"net/http"','"net/http"\n "net/http/httptest"\n "reflect"')
i=s.index('		begin := time.Now()')
j=s.index('		status := 0',i)
s=s[:i]+'''		do:=func(phase,uri string,dst any)(int,string){
		begin := time.Now()
		mark:=&http.FieldMark{Phase:phase}
		budget:=10*time.Second
		if phase!="first" {budget=1500*time.Millisecond}
		ctx, cancel := context.WithTimeout(context.WithValue(t.Context(),http.FieldKey{},mark),budget)
		defer cancel()
		req:=httptest.NewRequestWithContext(ctx,http.MethodGet,"/api/v1/"+uri,nil)
		req.Header.Set("Authorization","Bearer "+info.Token)
		rec:=httptest.NewRecorder()
		c.ServeEmbedded(rec,req)
		resp:=rec.Result()
		var err error
		out:=dst
'''+s[j:]
i=s.index('		fmt.Printf("PAGE\\t%s')
j=s.index('		return status == 200',i)
s=s[:i]+'''		fmt.Printf("ROUTE\\t%s\\t%s\\t%s\\t%d\\t%s\\t%d\\t%d\\n",m,name,phase,status,count,mark.Count.Load(),time.Since(begin).Milliseconds())
		return status,count
		}
		if name=="author" {path+="&cache=prefer"}
		status,_:=do("first",path,out)
		if status==200 && !strings.HasPrefix(name,"preview/") && !strings.Contains(name,"/next") {
			if u,_:=url.Parse(path);u.Query().Get("cursor")=="" {
				for _,stage:=range []string{"offline","weak"}{
					if _,ok:=out.(*FeedPage);ok{
						q:=u.Query()
						q.Set("cache","display")
						q.Set("preview","read")
						var preview FeedPage
						if code,_:=do(stage+"-preview",u.Path+"?"+q.Encode(),&preview);code==200&&preview.WarmFresh&&(len(preview.Items)+len(preview.Shelves)+len(preview.Filters)>0){continue}
					}
					do(stage,path,reflect.New(reflect.TypeOf(out).Elem()).Interface())
				}
			}
		}
'''+s[j:]
s=s.replace(' || idx == 0 ||',' ||').replace('time.Sleep(350 * time.Millisecond)','time.Sleep(225 * time.Millisecond)')
s=s.replace('if ch == "category" && cursor == "" {','if ch == "category" && cursor == "" {').replace('fqPage("charts/"+group.Label','time.Sleep(220*time.Millisecond)\n fqPage("charts/"+group.Label')
s=s.replace('p := fqPage(name, "category", f, "")','time.Sleep(220*time.Millisecond)\n p := fqPage(name, "category", f, "")')
(d/'route_test.go').write_text(s)
mapping={str(src):str(d/'route_test.go'),next(k for k in over if k.endswith('/roundtrip.go')):str(d/'route_http.go')}
(d/'routes.json').write_text(json.dumps({'Replace':mapping}))
env=dict(os.environ,MYDOUYIN_PAGE_PROBE='1',MYDOUYIN_ALL_FILTERS='1')
subprocess.run(['go','test','-overlay',str(d/'routes.json'),'-c','-o',str(d/'route.test'),'./internal/core'],cwd=root,check=True)
with tempfile.TemporaryDirectory() as guest:
 env.update(HOME=guest,XDG_CONFIG_HOME=guest,XDG_CACHE_HOME=guest)
 with (d/'routes.log').open('w') as out:
  subprocess.run([str(d/'route.test'),'-test.v','-test.parallel=8','-test.timeout=24m','-test.run=^TestPageProbe$'],cwd=guest,check=True,env=env,stdout=out,stderr=subprocess.STDOUT)
