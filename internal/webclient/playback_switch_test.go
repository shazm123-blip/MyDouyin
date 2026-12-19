package webclient_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func runPlayerScript(t *testing.T, script string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	for _, name := range []string{"media.js", "player.js", "ui.js", "reader.js"} {
		b, err := os.ReadFile(filepath.Join("static", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", playerHarness+script)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

const playerHarness = `
import assert from 'node:assert/strict'
import {openItem} from './player.js'
import {mountMedia} from './media.js'
const videos=[], menus=[], releases=[], sources=[]
const tick = () => new Promise(resolve => setImmediate(resolve))
class Element extends EventTarget {
  children=[]; classList={toggle(){}}; paused=true; playbackRate=1; duration=120; currentTime=0
  append(...nodes){this.children.push(...nodes)}
  replaceChildren(...nodes){this.children=nodes}
  querySelectorAll(){return []}
  setAttribute(){} removeAttribute(){} load(){}
  set src(value){sources.push(value);this.url=value}
  get src(){return this.url}
  canPlayType(){return 'maybe'}
  play(){this.paused=false;return Promise.resolve()}
  pause(){this.paused=true}
}
globalThis.document=Object.assign(new EventTarget(),{createElement(tag){
  const el=new Element()
  if(tag==='video') videos.push(el)
  if(tag==='select') menus.push(el)
  return el
}})
const card={source:'bili',id:'clip',title:'title'}
const reply=data=>new Response(JSON.stringify(data))
const outer=new AbortController()
`

func TestWebQualitySwitch(t *testing.T) {
	runPlayerScript(t, `
let count=0,resolve
globalThis.fetch=async (path,opts)=>{
  if(opts.method==='DELETE') releases.push(path)
  if(path.includes('/detail?'))return reply({card})
  if(!path.endsWith('/play'))return reply({})
  const session={...card,sessionId:String(++count),streamUrl:'/clip'+count+'.mp4',qualities:[{id:'720'},{id:'1080'}]}
  if(count===1)return reply(session)
  return new Promise(done=>{resolve=()=>done(reply(session))})
}
await openItem(new Element(),card,outer.signal)
const old=videos[0]
old.playbackRate=1.5
old.currentTime=20
menus[0].value='1080'
menus[0].dispatchEvent(new Event('change'))
assert.equal(old.paused,false)
const stale=resolve
menus[0].value='720'
menus[0].dispatchEvent(new Event('change'))
old.currentTime=23
old.pause()
resolve()
stale()
await tick()
const next=videos[1]
next.dispatchEvent(new Event('loadedmetadata'))
assert.equal(videos.length,2)
assert.equal(next.src,'/clip3.mp4')
assert.equal(next.currentTime,23)
assert.equal(next.playbackRate,1.5)
assert.equal(next.paused,true)
assert.deepEqual(releases.sort(),['/api/v1/play/1','/api/v1/play/2'])
outer.abort()
assert.equal(releases.length,3)
`)
}

func TestWebPlaybackCancellation(t *testing.T) {
	t.Run("leave while settings are pending", func(t *testing.T) {
		runPlayerScript(t, `
let finishSettings, sessions = 0
globalThis.fetch = async (path, opts) => {
  if (path.includes('/detail?')) return reply({card})
  // Ignore abort until explicitly released, as if response parsing were already in flight.
  if (path.endsWith('/settings')) return new Promise(done => { finishSettings = () => done(reply({})) })
  if (path.endsWith('/play')) return reply({...card, sessionId:String(++sessions), title:'obsolete', streamUrl:'/old.mp4'})
  if (opts.method === 'DELETE') releases.push(path)
  return reply({})
}
const root = new Element()
const opening = openItem(root, card, outer.signal)
await tick()
assert.equal(sessions, 1)
const heading = root.children[0].children[1]
const stage = root.children[1].children[0].children[0]
const loading = stage.children[0]
outer.abort()
const beforeSettings = releases.slice()
finishSettings()
await opening
await tick()
assert.equal(heading.textContent, card.title)
assert.equal(stage.children[0], loading)
assert.deepEqual([videos.length, menus.length, sources.length], [0, 0, 0])
assert.deepEqual(releases, ['/api/v1/play/1'])
assert.deepEqual(beforeSettings, releases, 'release should not wait for settings')
`)
	})
	t.Run("switch route before settings arrive", func(t *testing.T) {
		runPlayerScript(t, `
let finishSettings
globalThis.fetch = async (path, opts) => {
  if (path.includes('/detail?')) return reply({card, routes:[{id:'a'}, {id:'b'}]})
  if (path.endsWith('/settings')) return new Promise(done => { finishSettings = () => done(reply({})) })
  if (path.endsWith('/play')) {
    const id = JSON.parse(opts.body).routeId
    return reply({...card, sessionId:id, title:id, streamUrl:'/'+id+'.mp4'})
  }
  if (opts.method === 'DELETE') releases.push(path)
  return reply({})
}
const root = new Element()
const opening = openItem(root, card, outer.signal)
await tick()
menus[0].value = 'b'
menus[0].dispatchEvent(new Event('change'))
await tick()
const beforeSettings = releases.slice()
finishSettings()
await opening
await tick()
outer.abort()
assert.deepEqual(sources, ['/b.mp4'])
assert.equal(root.children[0].children[1].textContent, 'b')
assert.deepEqual(releases, ['/api/v1/play/a', '/api/v1/play/b'])
assert.deepEqual(beforeSettings, ['/api/v1/play/a'])
`)
	})
	t.Run("detached selector cannot restart playback", func(t *testing.T) {
		runPlayerScript(t, `
let sessions = 0
globalThis.fetch = async (path, opts) => {
  if (path.includes('/detail?')) return reply({card})
  if (path.endsWith('/play')) return reply({...card, sessionId:String(++sessions), isLive:true,
    streamUrl:'/live.mp4', qualities:[{id:'720'}, {id:'1080'}]})
  if (opts.method === 'DELETE') releases.push(path)
  return reply({})
}
await openItem(new Element(), card, outer.signal)
outer.abort()
menus[0].dispatchEvent(new Event('change'))
await tick()
assert.equal(sessions, 1)
assert.deepEqual(sources, ['/live.mp4'])
assert.deepEqual(releases, ['/api/v1/play/1'])
`)
	})
	t.Run("pre-cancelled progressive and native HLS", func(t *testing.T) {
		runPlayerScript(t, `
Object.defineProperty(globalThis, 'navigator', {value:{vendor:'Apple Computer, Inc.'}})
outer.abort()
const stage = new Element()
stage.append('new page')
for (const streamUrl of ['/old.mp4', '/old.m3u8']) {
  const video = new Element()
  mountMedia(stage, video, {streamUrl, audioUrl:'/old.aac', cover:'/old.jpg',
    subtitles:[{url:'/old.vtt'}]}, 0, outer.signal)
  assert.equal(video.poster, undefined)
  assert.equal(video.children.length, 0)
}
await tick()
assert.deepEqual(sources, [])
assert.deepEqual(stage.children, ['new page'])
`)
	})
	t.Run("abort during source attachment", func(t *testing.T) {
		runPlayerScript(t, `
const stage = new Element(), video = new Element()
let resets = 0
video.load = () => { resets++ }
Object.defineProperty(video, 'src', {set(value) {
  sources.push(value)
  outer.abort()
}})
mountMedia(stage, video, {streamUrl:'/clip.mp4', audioUrl:'/extra.aac'}, 0, outer.signal)
await tick()
assert.deepEqual(sources, ['/clip.mp4'])
assert.equal(resets, 1)
assert.equal(video.paused, true)
`)
	})
	t.Run("progress is flushed before releasing active session", func(t *testing.T) {
		runPlayerScript(t, `
const events = []
globalThis.fetch = async (path, opts) => {
  if (path.includes('/detail?')) return reply({card})
  if (path.endsWith('/play')) return reply({...card, sessionId:'active', streamUrl:'/clip.mp4'})
  if (path.endsWith('/progress')) events.push(JSON.parse(opts.body).positionSec)
  if (opts.method === 'DELETE') events.push(path)
  return reply({})
}
await openItem(new Element(), card, outer.signal)
videos[0].currentTime = 35
outer.abort()
outer.abort()
assert.deepEqual(events, [35, '/api/v1/play/active'])
`)
	})
	t.Run("late autoplay rejection cannot expose resume button", func(t *testing.T) {
		runPlayerScript(t, `
const stage = new Element(), video = new Element()
let rejectPlay, plays = 0
video.play = () => {
  plays++
  return new Promise((_, reject) => { rejectPlay = reject })
}
mountMedia(stage, video, {streamUrl:'/clip.mp4'}, 0, outer.signal)
await tick()
outer.abort()
rejectPlay(new DOMException('blocked', 'NotAllowedError'))
await tick()
const resume = stage.children[2]
assert.equal(resume.hidden, true)
resume.dispatchEvent(new Event('click'))
assert.equal(plays, 1)
`)
	})
}
