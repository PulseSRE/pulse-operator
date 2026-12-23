#!/usr/bin/env python3
"""Build the folder to submit to OpenShift's community operator catalog.

Writes operators/pulse-operator/ in the layout that
redhat-openshift-ecosystem/community-operators-prod expects. It does not
fork, commit or open anything: copying the result into a fork and opening the
PR is a deliberate, separate step.

The first version in that catalog must have no spec.replaces, because the
versions released before it exist only in our own catalog. Later submissions
pass --replaces with the version already in the community catalog.

Usage:
    scripts/community-bundle.py 2.41.0 OUT_DIR
    scripts/community-bundle.py 2.42.0 OUT_DIR --replaces 2.41.0
"""
import argparse
import datetime
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = "pulse-operator"
OCP_VERSIONS = [f"v4.{minor}" for minor in range(12, 23)]
REVIEWERS = ["alimobrem"]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("version")
    parser.add_argument("out", type=Path)
    parser.add_argument("--replaces", default="", help="version already in the community catalog")
    args = parser.parse_args()
    version = args.version.removeprefix("v")
    replaces = args.replaces.removeprefix("v")

    package_dir = args.out / "operators" / PACKAGE
    target = package_dir / version
    if target.exists():
        print(f"error: {target} already exists", file=sys.stderr)
        return 1

    # bump-bundle-version.py edits the bundle next to it, so run a copy.
    work = args.out / ".work"
    shutil.rmtree(work, ignore_errors=True)
    shutil.copytree(ROOT / "bundle", work / "bundle")
    shutil.copytree(ROOT / "scripts", work / "scripts")
    try:
        subprocess.run(
            [sys.executable, "scripts/bump-bundle-version.py", version, "--replaces", replaces],
            cwd=work,
            check=True,
        )
        csv = work / "bundle/manifests/pulse-operator.clusterserviceversion.yaml"
        created = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        text = csv.read_text()
        anchor = "    capabilities: "
        if text.count(anchor) != 1:
            raise SystemExit("error: cannot place createdAt, the CSV has no single capabilities annotation")
        csv.write_text(text.replace(anchor, f'    createdAt: "{created}"\n{anchor}'))
        shutil.copytree(work / "bundle", target)
    finally:
        shutil.rmtree(work, ignore_errors=True)

    template = ["---", "catalog_templates:", "  - template_name: basic.yaml", "    channels: [alpha]"]
    if replaces:
        template.append(f"    replaces: {PACKAGE}.v{replaces}")
    (target / "release-config.yaml").write_text("\n".join(template) + "\n")

    catalogs = ", ".join(f'"{v}"' for v in OCP_VERSIONS)
    reviewers = "\n".join(f"  - {r}" for r in REVIEWERS)
    (package_dir / "ci.yaml").write_text(
        f"---\nreviewers:\n{reviewers}\nfbc:\n  enabled: true\n"
        "  version_promotion_strategy: review-needed\n  catalog_mapping:\n"
        f"    - template_name: basic.yaml\n      catalog_names: [{catalogs}]\n      type: olm.template.basic\n"
    )
    print(f"wrote {package_dir}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
