// Run the actual download page script with deterministic browser and release responses.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'

const html = readFileSync(new URL('../docs/index.html', import.meta.url), 'utf8')
const script = html.slice(html.lastIndexOf('<script>') + 8, html.lastIndexOf('</script>'))
const apk = (abi, version = '2.3.4') => 'mydouyin-tv-' + version + '-' + abi + '.apk'
const all = [apk('universal'), apk('arm64-v8a'), apk('armeabi-v7a')]
const tick = () => new Promise(resolve => setImmediate(resolve))

async function page({ua = 'Android TV', hints, assets = all, late = false, lang = 'zh'}) {
  const nodes = new Map()
  const get = id => {
    if (!nodes.has(id)) nodes.set(id, {
      id, dataset: {}, classList: {toggle() {}}, setAttribute() {},
      addEventListener(type, handler) { this[type] = handler },
      parentElement: {prepend(node) { get('list').first = node.id }},
    })
    return nodes.get(id)
  }
  const document = {documentElement: {}, getElementById: get, querySelector: () => null, querySelectorAll: () => []}
  let finish
  const slow = new Promise(resolve => { finish = resolve })
  const navigator = {userAgent: ua, userAgentData: hints && {
    async getHighEntropyValues(keys) {
      if (hints instanceof Error) throw hints
      if (late) await slow
      return Object.fromEntries(keys.map(k => [k, hints[k]]))
    },
  }}
  vm.runInNewContext(script, {
    document, navigator, URLSearchParams, location: {hash: '', search: '?lang=' + lang},
    window: {addEventListener() {}}, IntersectionObserver: class {},
    async fetch(url) {
      if (!late) await slow
      return {ok: url.endsWith('mobile-latest') && !!assets, json: async () => ({assets: assets.map(name => ({name}))})}
    },
  })
  await tick()
  finish()
  await tick()
  return get
}

for (const [bits, abi, card] of [['32', 'armeabi-v7a', 'dlAndroidArmv7'], ['64', 'arm64-v8a', 'dlAndroidArm64']]) {
  for (const late of [false, true]) {
    test('ARM ' + bits + ' with ' + (late ? 'late hints' : 'late assets'), async () => {
      const get = await page({hints: {architecture:'arm', bitness:bits}, late, lang: late ? 'en' : 'zh'})
      assert.ok(get('primaryDl').href.endsWith(apk(abi)))
      assert.ok(get('primaryDlText').textContent.includes(abi))
      assert.ok(get('secondaryDl').href.endsWith(apk('universal')))
      assert.equal(get('list').first, card)
      assert.equal(get('adbCode').textContent, 'adb install ' + apk(abi))
      assert.equal(get('copyAdbBtn').dataset.copy, get('adbCode').textContent)
    })
  }
}

test('unknown or non-ARM browser uses universal and never defaults to 64-bit', async () => {
  for (const hints of [undefined, {architecture:'arm'}, {architecture:'x86',bitness:'64'}]) {
    const get = await page({hints})
    assert.ok(get('primaryDl').href.endsWith(apk('universal')))
    assert.equal(get('secondaryDl').href, '#android')
  }
})
test('never mix a stale split with the current universal APK', async () => {
  const get = await page({hints:{architecture:'arm',bitness:'32'}, assets:[apk('armeabi-v7a','1.0.0'),apk('universal')]})
  assert.ok(get('primaryDl').href.endsWith(apk('universal')))
  assert.equal(get('dlAndroidArmv7').hidden, true)
})
test('rolling release may still list older packages before the newest set', async () => {
  const assets = [apk('universal','2.3.9'), apk('arm64-v8a','2.3.9'), apk('arm64-v8a','2.3.10'), apk('universal','2.3.10')]
  const get = await page({ua:'Android; arm64-v8a', assets})
  assert.ok(get('primaryDl').href.endsWith(apk('arm64-v8a','2.3.10')))
  assert.ok(get('secondaryDl').href.endsWith(apk('universal','2.3.10')))
})
test('ambiguous ABI or denied browser hints keep the universal fallback', async () => {
  for (const ua of ['Android; aarch64', 'Android; arm64-v8a,armeabi-v7a']) {
    const get = await page({ua, hints:new Error('denied')})
    assert.ok(get('primaryDl').href.endsWith(apk('universal')))
  }
})
test('explicit 32-bit Android ABI works without the release service', async () => {
  const get = await page({ua:'Android 9; armeabi-v7a', assets:null})
  const version = readFileSync(new URL('../mobile-version.txt', import.meta.url),'utf8').trim()
  assert.ok(get('primaryDl').href.endsWith(apk('armeabi-v7a', version)))
})
test('the computer downloading for a TV cannot determine the target ABI', async () => {
  const get = await page({ua:'Windows', hints:{architecture:'arm',bitness:'64'}})
  assert.ok(get('mobileDl').href.endsWith(apk('universal')))
  assert.equal(get('copyAdbBtn').dataset.copy, 'adb install ' + apk('universal'))
})
test('manual APK choice updates the displayed and copied ADB command', async () => {
  const get = await page({ua:'Windows'})
  for (const [card, abi] of [['Armv7','armeabi-v7a'], ['Arm64','arm64-v8a'], ['Universal','universal']]) {
    get('dlAndroid' + card).click()
    assert.equal(get('adbCode').textContent, 'adb install ' + apk(abi))
    assert.equal(get('copyAdbBtn').dataset.copy, get('adbCode').textContent)
  }
})
