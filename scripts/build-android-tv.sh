#!/usr/bin/env bash
# Android TV 9+ release: arm64-v8a, armeabi-v7a and universal. Debug stays universal.
# Usage: scripts/build-android-tv.sh [--skip-core] [--test] [--version X.Y.Z]
#        [--local-sign | --release-dir DIR] [debug|release]
# --local-sign signs a local release with the Android debug key. Never publish it.
# --release-dir requires the release keystore in tv/android/keystore.properties.
# --skip-core reuses BOTH previously built libraries.
# Environment: JAVA_HOME (default: Homebrew OpenJDK 17 or 21), ANDROID_HOME
# (default: ~/Library/Android/sdk or /opt/homebrew/share/android-commandlinetools).
# A release build is signed when tv/android/keystore.properties names a key, and
# left unsigned otherwise.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP="$ROOT/tv/android"

VARIANT=debug
SKIP_CORE=0
RUN_TESTS=0
RELEASE_DIR=""
LOCAL_SIGN=0
VERSION=""
ABIS=(arm64-v8a armeabi-v7a)
while [[ $# -gt 0 ]]; do
	case "$1" in
	--version) VERSION=$2; shift 2 ;;
	--local-sign) LOCAL_SIGN=1; shift ;;
	--abi) echo "Release builds produce all three APKs. Use build-android-tv-core.sh --abi for native diagnostics." >&2; exit 2 ;;
	--skip-core) SKIP_CORE=1; shift ;;
	--test) RUN_TESTS=1; shift ;;
	debug|release) VARIANT="$1"; shift ;;
	--release-dir) RELEASE_DIR="$2"; shift 2 ;;
	-h|--help) sed -n '2,11p' "$0"; exit 0 ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done
if [[ $LOCAL_SIGN == 1 && ( $VARIANT != release || -n $RELEASE_DIR ) ]]; then
	echo "--local-sign is for local release builds only" >&2; exit 2
fi
if [[ -n $RELEASE_DIR && ( $VARIANT != release || ! -d $RELEASE_DIR ) ]]; then
	echo "--release-dir requires a release build and an existing directory" >&2; exit 2
fi
if [[ -n $RELEASE_DIR && ! -s "$APP/keystore.properties" ]]; then
	echo "Release signing requires tv/android/keystore.properties. Local debug keys are not accepted." >&2
	exit 1
fi
[[ -n $VERSION ]] || VERSION="$(<"$ROOT/mobile-version.txt")"
[[ $VERSION =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "invalid version: $VERSION" >&2; exit 2; }
if [[ -n $RELEASE_DIR && $RELEASE_DIR != /* ]]; then
	RELEASE_DIR="$PWD/$RELEASE_DIR"
fi

if [[ -z "${JAVA_HOME:-}" ]]; then
	for candidate in \
		/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home \
		/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home; do
		if [[ -x "$candidate/bin/java" ]]; then
			JAVA_HOME="$candidate"
			break
		fi
	done
fi
export JAVA_HOME="${JAVA_HOME:-/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home}"
if [[ -z "${ANDROID_HOME:-}" ]]; then
	for candidate in "$HOME/Library/Android/sdk" /opt/homebrew/share/android-commandlinetools; do
		if [[ -d "$candidate/platforms" ]]; then
			ANDROID_HOME="$candidate"
			break
		fi
	done
fi
export ANDROID_HOME="${ANDROID_HOME:-/opt/homebrew/share/android-commandlinetools}"
export ANDROID_SDK_ROOT="$ANDROID_HOME"
[[ -x "$JAVA_HOME/bin/java" ]] || { echo "JDK not found at JAVA_HOME=$JAVA_HOME" >&2; exit 1; }
[[ -d "$ANDROID_HOME/platforms" ]] || { echo "Android SDK not found at ANDROID_HOME=$ANDROID_HOME" >&2; exit 1; }

gradle=(./gradlew --console=plain)
app_build="$APP/app/build"
core_libs="$APP/app/src/main/jniLibs"
asset_prefix=mydouyin-tv

if [[ $SKIP_CORE -eq 0 ]]; then
	echo "==> Go core (scripts/build-android-tv-core.sh)"
	"$ROOT/scripts/build-android-tv-core.sh"
fi

for abi in "${ABIS[@]}"; do
	[[ -s "$core_libs/$abi/libmydouyin_core.so" ]] || {
		echo "Missing $abi core. Rebuild without --skip-core." >&2; exit 1
	}
done

cd "$APP"
tasks=()
[[ $RUN_TESTS -eq 1 ]] && tasks+=(testDebugUnitTest)
if [[ $VARIANT == release ]]; then tasks+=(-PtvSplitApks=1 assembleRelease); else tasks+=(assembleDebug); fi
echo "==> Android TV $VERSION ${tasks[*]}"
"${gradle[@]}" "-PtvVersion=$VERSION" "-PtvLocalSigning=$LOCAL_SIGN" "${tasks[@]}"

out="$app_build/outputs/apk/$VARIANT"
python3 - "$out" "$VERSION" "$VARIANT" "$RELEASE_DIR" "$LOCAL_SIGN" "$ROOT" "$asset_prefix" <<'PYAPK'
import hashlib, json, os, pathlib, re, shutil, subprocess, sys, zipfile

_, directory, version, variant, release, local, root, prefix = sys.argv
out = pathlib.Path(directory)
meta = json.loads((out / 'output-metadata.json').read_text())
targets = {'arm64-v8a': (2, 183), 'armeabi-v7a': (1, 40)}
expected = {'universal'}
if variant == 'release':
    expected.update(targets)
major, minor, patch = map(int, version.split('.'))
version_code = major * 10000 + minor * 100 + patch
apks = {}
for item in meta['elements']:
    filters = item['filters']
    abi = filters[0]['value'] if filters else 'universal'
    if filters and (len(filters) != 1 or filters[0]['filterType'] != 'ABI' or abi not in targets):
        sys.exit(f'Unexpected filters: {filters}')
    if abi in apks or item['versionName'] != version + '-tv' or item['versionCode'] != version_code:
        sys.exit(f'Duplicate ABI or incorrect version: {abi}')
    apk = out / item['outputFile']
    required = set(targets) if not filters else {abi}
    with zipfile.ZipFile(apk) as package:
        actual = {n.split('/')[1] for n in package.namelist() if n.startswith('lib/') and n.endswith('.so')}
        if actual != required or package.testzip() is not None:
            sys.exit(f'Unexpected libraries or damaged archive: {apk} ({actual})')
        for arch in required:
            bits, machine = targets[arch]
            with package.open(f'lib/{arch}/libmydouyin_core.so') as lib:
                hdr = lib.read(20)
            if hdr[:6] != b'\x7fELF' + bytes([bits, 1]) or int.from_bytes(hdr[18:20], 'little') != machine:
                sys.exit(f'Invalid native library for {arch}')
    apks[abi] = apk
    print(f'==> {apk} ({abi}, {apk.stat().st_size / (1 << 20):.2f} MiB)')
if set(apks) != expected:
    sys.exit(f'Expected {expected}, got {set(apks)}')
if variant == 'release' and local != '1' and not pathlib.Path('keystore.properties').is_file():
    if release:
        sys.exit('Release signing configuration missing')
    print('Unsigned release. Configure keystore.properties or use --local-sign for local installation.')
elif variant == 'release':
    tools = pathlib.Path(os.environ['ANDROID_HOME']) / 'build-tools'
    signers = [p for p in tools.glob('*/apksigner') if re.fullmatch(r'\d+(?:\.\d+)*', p.parent.name)]
    if not signers:
        sys.exit('Missing apksigner in Android SDK build-tools')
    signer = max(signers, key=lambda p: tuple(map(int, p.parent.name.split('.'))))
    expected_cert = os.environ.get('TV_SIGNER_SHA256', '').replace(':', '').strip().lower() if local != '1' else ''
    for apk in apks.values():
        manifest = subprocess.check_output([signer.with_name('aapt'), 'dump', 'badging', apk], text=True)
        package = manifest.splitlines()[0]
        if f"versionCode='{version_code}'" not in package or f"versionName='{version}-tv'" not in package:
            sys.exit(f'APK manifest version mismatch: {package}')
        report = subprocess.check_output([signer, 'verify', '--print-certs', apk], text=True)
        certs = re.findall(r'^Signer #\d+ certificate SHA-256 digest: ([a-fA-F0-9]{64})$', report, re.M)
        if len(certs) != 1 or (expected_cert and certs[0].lower() != expected_cert):
            sys.exit(f'Unexpected signing certificate: {apk}')
        if local != '1' and re.search(r'CN\s*=\s*Android Debug\b', report, re.I):
            sys.exit('Refusing Android Debug certificate for publication')
        expected_cert = certs[0].lower()
    print(f'==> Verified signer SHA-256: {expected_cert}')
if release or local == '1':
    dest = (pathlib.Path(release) if release else pathlib.Path(root) / 'build.noindex') / 'android-tv'
    dest.mkdir(parents=True, exist_ok=True)
    hashes = {}
    for abi, apk in sorted(apks.items()):
        name = f'{prefix}-{version}-{abi}.apk'
        shutil.copyfile(apk, dest / name)
        hashes[name] = hashlib.sha256(apk.read_bytes()).hexdigest()
        print(f'==> {dest / name}')
    sums = (dest.parent if release else dest) / 'SHA256SUMS'
    lines = []
    if release and sums.is_file():
        lines = [line for line in sums.read_text().splitlines() if len(line.split()) < 2 or line.split()[1] not in hashes]
    lines.extend(f'{digest}  {name}' for name, digest in hashes.items())
    tmp = sums.with_suffix('.tmp')
    tmp.write_text('\n'.join(lines) + '\n')
    tmp.replace(sums)
PYAPK
