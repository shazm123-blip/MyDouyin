"""Replay the same D-pad sequence on a previous Rail.kt and the current one."""
import argparse
from pathlib import Path
import shutil
import subprocess
import tempfile
import xml.etree.ElementTree as ET

root = Path(__file__).resolve().parents[3]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--baseline", type=Path, required=True, help="checkout before the Rail change")
args = parser.parse_args()
tv = Path("tv/android")
test = tv / "app/src/test/java/dev/margbug/mydouyin/tv/ui/TvNavigationAndModalTest.kt"
rail = tv / "app/src/main/java/dev/margbug/mydouyin/tv/ui/Rail.kt"
source = (root/test).read_text()
# Use the actual test setup and focus targets. Replace its assertions with a
# count, since an older implementation can have both hidden and zero-size rows.
begin = source.index("        composeRule.onNodeWithContentDescription(history).assertIsSelected()")
focus = source.index("        composeRule.runOnIdle { rail.requestFocus() }", begin)
check = source.index("        fun checkRow(", focus)
end = source.index("    @Test", check)
probe = source[:begin] + source[focus:check] + """
        val visible = mutableListOf<String>()
        for ((i, label) in names.withIndex()) {
            if (i > 0) press(Key.DirectionDown)
            val row = composeRule.onAllNodes(hasText(label) and androidx.compose.ui.test.isFocused())
                .fetchSemanticsNodes().singleOrNull() ?: continue
            val dp = composeRule.density.density
            if (row.size.height >= 40 * dp - 1 && row.positionInRoot.y >= 28 * dp - 1 &&
                row.positionInRoot.y + row.size.height <= 272 * dp + 1) visible += label
        }
        println("RAIL sdk=${RuntimeEnvironment.getApiLevel()} visible=${visible.size}/${names.size} $visible")
    }

""" + source[end:]
work = root / "build.noindex"
work.mkdir(exist_ok=True)
with tempfile.TemporaryDirectory(dir=work) as directory:
    dest = Path(directory)
    names = subprocess.check_output(["git", "ls-files", "-co", "--exclude-standard", "-z", str(tv),
                                     "mobile-version.txt", "internal/core/testdata/contract_fixtures.json"],
                                    cwd=root).decode().strip("\0").split("\0")
    for name in names:
        if not (root/name).is_file():
            continue
        (dest/name).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(root/name, dest/name)
    (dest/test).write_text(probe)
    for label, tree in (("before", args.baseline), ("after", root)):
        shutil.copy2(tree/rail, dest/rail)
        result = subprocess.run(["bash", "./gradlew", "--offline", ":app:testDebugUnitTest", "--rerun", "--tests",
                                 "*TvNavigationAndModalTest.shortRailScrollsThroughAllTargets*"], cwd=dest/tv,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        if result.returncode:
            raise RuntimeError(result.stdout[-3400:])
        report = next((dest/tv/"app/build/test-results/testDebugUnitTest").glob("*TvNavigationAndModalTest.xml"))
        lines = [s for s in ET.parse(report).findtext("system-out", "").splitlines() if "RAIL sdk=" in s]
        if len(lines) != 2:
            raise RuntimeError("Expected two SDK runs, found " + repr(lines))
        for line in lines:
            print(label, line, flush=True)
