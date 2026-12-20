from pathlib import Path
import csv,subprocess,json
here=Path(__file__).resolve().parent
root=here.parents[2]
d=root/'build.noindex/field/qa'
d.mkdir(parents=True,exist_ok=True)
files={}
def write(source,name,code):
 p=d/name
 p.write_text(code)
 files[str(root/source)]=str(p)
src=Path(subprocess.check_output(['go','env','GOROOT'],text=True).strip())/'src/net/http/roundtrip.go'
write(src,'rt.go',src.read_text().replace('import _ "unsafe"', '''import "sync/atomic"
import "time"
import "errors"
import _ "unsafe"''').replace('return t.roundTrip(req)','''FieldCount.Add(1)
 switch FieldCondition.Load(){
 case 1:return nil,errors.New("isolated QA offline")
 case 2:select {case <-time.After(500*time.Millisecond):case <-req.Context().Done():return nil,req.Context().Err()}
 }
 return t.roundTrip(req)''')+'''
var FieldCount atomic.Int64
var FieldCondition atomic.Int64
''')
rows=list(csv.reader((here.parent/'pages.csv').open(encoding='utf-8-sig')))
code=(here/'sweep.go.in').read_text()
for name,device in [('Apple','Mac'),('TV','Android TV')]:
 ids=[r[1]+'/'+r[3].split()[0] for r in rows if r[2]=='客户端频道' and r[0]==device]
 code+='\nvar field'+name+'=[]string{'+','.join(map(json.dumps,ids))+'}\n'
write('internal/core/field_qa.go','field.go',code)
write('internal/assetcache/field_qa.go','clock.go','''package assetcache
import "time"
func(s *Store) FieldClock(now func()time.Time){s.now=now}
''')
for kind in ('ios','tv'):
 p=Path('cmd')/(kind+'core')/'main.go'
 s=(root/p).read_text()
 if kind=='ios':
  s=s.replace('c, err := core.Start(dataDir, cacheDir, cfg)','''base:=filepath.Join(filepath.Dir(filepath.Dir(dataDir)),"tmp")
  guest,ge:=os.MkdirTemp(base,"guest-field-")
  if ge!=nil{return infoJSON(core.Info{Error:ge.Error()})}
  os.Setenv("HOME",guest)
  dataDir=filepath.Join(guest,"Library","Application Support")
  cacheDir=filepath.Join(guest,"Library","Caches")
  cfg.ConfigDir=dataDir
  c, err := core.Start(dataDir, cacheDir, cfg)''').replace('running = c','running = c\n go c.FieldSweep(base,false)')
 else:
  s=s.replace('running = c','running = c\n go c.FieldSweep(cacheDir,true)')
 write(p,kind+'.go',s)
(d/'main.go').write_text('''package main
import ("os"; "path/filepath";"douyin/internal/core")
func main(){base:=os.Args[1];guest,err:=os.MkdirTemp(base,"field-");if err!=nil {panic(err)}
defer os.RemoveAll(guest)
tv:=len(os.Args)>2
modes:=core.AppleProfileModes
if tv {modes=core.TVProfileModes}
os.Setenv("HOME",guest)
c,err:=core.Start(filepath.Join(guest,"profile"),filepath.Join(guest,"cache"),core.Config{EnabledModes:modes,DisablePlugins:true,DisableWebView:true});if err!=nil{panic(err)}
defer c.Stop()
c.FieldSweep(base,tv)}
''')
(d/'overlay.json').write_text(json.dumps(dict(Replace=files)))
