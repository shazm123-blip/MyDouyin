"""Create an opt-in Go overlay for an isolated test build, never a release."""
from pathlib import Path
import json,subprocess
root=Path(__file__).resolve().parents[3]
d=root/'build.noindex/field/qa'
overlay=json.loads((d/'overlay.json').read_text())
files=overlay['Replace']
src=(d/'route_test.go').read_text()
s=src[:src.index('// TestPageProbe')].replace('"testing"','"sync"\n "path/filepath"').replace('"slices"','')
s+='''func (c *Core) FieldRoutes(dir string, tv bool) {
 f,err:=os.Create(filepath.Join(dir,"routes.tsv"))
 if err!=nil{return}
 defer f.Close()
 defer fmt.Fprintln(f,"END")
 modes:=AppleProfileModes
 if tv{modes=TVProfileModes}
 type SearchResponse struct{ Sections []SearchSection }
'''
s+=src[src.index('	info := c.Info()'):src.index('// TestSlowEntryProbe')]
s=s.replace('get := func(t *testing.T, m Mode','get := func(m Mode').replace('get(t, ','get(').replace('t.Context()','context.Background()')
s=s.replace('fmt.Printf("ROUTE','fmt.Fprintf(f,"ROUTE').replace('fmt.Printf("FILTER','fmt.Sprintf("FILTER')
s=s.replace('t.Run("providers", func(t *testing.T) {','var wg sync.WaitGroup')
s=s.replace('t.Run(string(m), func(t *testing.T) {','wg.Add(1);go func(){defer wg.Done()').replace('t.Parallel()','')
s=s[:s.rindex('categories()')]+'''categories()
 }() }
 wg.Wait()
}
'''
s=s.replace('t.Errorf("unexpected saved preview for %s", name)','fmt.Fprintln(f,"MISMATCH",m,name)').replace('os.Getenv("MYDOUYIN_ALL_FILTERS") != "1"','false')
s=s.replace('225 * time.Millisecond','250 * time.Millisecond')
s=s.replace('status,_:=do("first",path,out)','''status,_:=do("first",path,out)''')
(d/'mobile.go').write_text(s)
files[str(root/'internal/core/field_routes.go')]=str(d/'mobile.go')
files[next(k for k in files if k.endswith('/roundtrip.go'))]=str(d/'route_http.go')
for kind in ('ios','tv'):
 src=Path(files[str(root/'cmd'/(kind+'core')/'main.go')])
 dst=d/(kind+'-sweep.go')
 dst.write_text(src.read_text().replace('go c.FieldSweep(','go c.FieldRoutes('))
 files[str(root/'cmd'/(kind+'core')/'main.go')]=str(dst)
(d/'mobile.json').write_text(json.dumps(overlay))
subprocess.run(['gofmt','-w',str(d/'mobile.go')],check=True)
