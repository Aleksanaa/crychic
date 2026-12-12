{
  lib,
  stdenvNoCC,
  buildGoLatestModule,
  pkgsBuildBuild,
  callPackage,
  # Release build: no store references, runs outside Nix.
  forDistribution ? false,
  commit ? "",
}:

# CGO is off, so Go cross-compiles without a C toolchain.
(buildGoLatestModule.override {
  stdenv = stdenvNoCC;
  go = pkgsBuildBuild.go_latest;
})
  (finalAttrs: {
    pname = "crychic-unwrapped";
    version = lib.trim (builtins.readFile ../VERSION);

    __structuredAttrs = true;

    src = lib.fileset.toSource {
      root = ../.;
      fileset = lib.fileset.unions [
        ../LICENSE
        ../VERSION
        ../version.go
        ../cmd
        ../internal
        ../go.mod
        ../go.sum
        ../assets/assets.go
        ../assets/icons
        ../assets/logo/crychic.svg
        ../assets/logo/tray
      ];
    };

    vendorHash = "sha256-2Lcmyf4LAGuXGgmsuxXzfF8+khqOcAkDvD12TwxLjrU=";

    subPackages = [ "cmd/crychic" ];
    # Tests cover internal/... and run once in checks.go instead of per target.
    doCheck = false;
    tags = [
      "goolm"
      "sqlite_fts5"
    ];
    # What `nsgo build` links in from cmd/crychic/nsgo.yaml.
    ldflags = [
      "-s"
      "-w"
      "-X github.com/nsgo-dev/nsgo/core.appName=Crychic"
      "-X github.com/nsgo-dev/nsgo/core.appID=${finalAttrs.passthru.appID}"
      "-X github.com/nsgo-dev/nsgo/core.appVersion=${finalAttrs.version}"
      "-X github.com/nsgo-dev/nsgo/core.appBuild=${finalAttrs.version}"
      "-X github.com/nsgo-dev/nsgo/core.appRelease=1"
    ]
    ++ lib.optionals (commit != "") [ "-X crychic.buildCommit=${commit}" ]
    ++ lib.optionals stdenvNoCC.hostPlatform.isWindows [ "-H=windowsgui" ];
    env = {
      CGO_ENABLED = "0";
    }
    // lib.optionalAttrs (forDistribution && stdenvNoCC.hostPlatform.isLinux) {
      # nixpkgs' Go defaults to the store's glibc.
      GO_LDSO =
        {
          x86_64-linux = "/lib64/ld-linux-x86-64.so.2";
          aarch64-linux = "/lib/ld-linux-aarch64.so.1";
        }
        .${stdenvNoCC.hostPlatform.system};
    };

    # Not preBuild, which the go-modules derivation also runs.
    postConfigure = lib.optionalString stdenvNoCC.hostPlatform.isWindows ''
      cp ${finalAttrs.passthru.windowsResources} cmd/crychic/crychic_windows.syso
    '';

    # Build platform tools; the host's would need darwin's cctools.
    nativeBuildInputs = lib.optionals forDistribution (
      [ pkgsBuildBuild.removeReferencesTo ]
      ++ lib.optionals stdenvNoCC.hostPlatform.isDarwin [ pkgsBuildBuild.rcodesign ]
    );

    postFixup = lib.optionalString forDistribution (
      ''
        for bin in $out/bin/*; do
          for ref in $(grep -aoE "$NIX_STORE/[a-z0-9]{32}-" "$bin" | sort -u); do
            remove-references-to -t "$ref" "$bin"
          done
        done
      ''
      + lib.optionalString stdenvNoCC.hostPlatform.isDarwin ''
        # Rewriting the paths broke the ad-hoc signature.
        for bin in $out/bin/*; do
          rcodesign sign --binary-identifier ${finalAttrs.passthru.appID} "$bin"
        done
      ''
    );

    allowedReferences = if forDistribution then [ ] else null;

    passthru = {
      appID = "crychic.moe";

      desktopItem = pkgsBuildBuild.makeDesktopItem {
        name = finalAttrs.passthru.appID;
        desktopName = "Crychic";
        comment = finalAttrs.meta.description;
        exec = "crychic";
        icon = finalAttrs.passthru.appID;
        startupWMClass = finalAttrs.passthru.appID;
        categories = [
          "Network"
          "InstantMessaging"
          "Chat"
        ];
      };

      # Icon and version resources for go build to link in.
      windowsResources =
        pkgsBuildBuild.runCommand "crychic-windows-resources"
          {
            nativeBuildInputs = with pkgsBuildBuild; [
              librsvg
              icoutils
              llvm
            ];
            rc = pkgsBuildBuild.replaceVars ../assets/contrib/windows/crychic.rc.in {
              inherit (finalAttrs) version;
              versionParts = lib.concatStringsSep "," (
                lib.take 4 (lib.splitVersion finalAttrs.version ++ lib.replicate 4 "0")
              );
            };
          }
          ''
            # nsgo's icon sizes; Windows takes PNG only at 256.
            for size in 16 20 24 32 40 48 64 256; do
              rsvg-convert -w $size -h $size ${../assets/logo/windows/crychic.svg} -o icon-$size.png
            done
            icotool -c -o crychic.ico icon-{16,20,24,32,40,48,64}.png -r icon-256.png
            llvm-windres --no-preprocess --target=${stdenvNoCC.hostPlatform.config} \
              -O coff "$rc" $out
          '';

      app = callPackage ./macos-app.nix { crychic-unwrapped = finalAttrs.finalPackage; };
      dmg = callPackage ./macos-dmg.nix { crychic-app = finalAttrs.passthru.app; };
      deb = callPackage ./debian-package.nix { crychic-unwrapped = finalAttrs.finalPackage; };
      tarball = callPackage ./linux-tarball.nix { crychic-unwrapped = finalAttrs.finalPackage; };

      releasePrefix = "crychic-${finalAttrs.version}-${stdenvNoCC.hostPlatform.parsed.kernel.name}-${stdenvNoCC.hostPlatform.parsed.cpu.name}";

      # This platform's release files, as linkFarm entries.
      releases =
        {
          linux = [
            {
              name = "${finalAttrs.passthru.releasePrefix}.deb";
              path = "${finalAttrs.passthru.deb}/crychic.deb";
            }
            {
              name = "${finalAttrs.passthru.releasePrefix}.tar.gz";
              path = "${finalAttrs.passthru.tarball}/crychic.tar.gz";
            }
          ];
          windows = [
            {
              name = "${finalAttrs.passthru.releasePrefix}.exe";
              path = "${finalAttrs.finalPackage}/bin/crychic.exe";
            }
          ];
          darwin = [
            {
              name = "${finalAttrs.passthru.releasePrefix}.dmg";
              path = "${finalAttrs.passthru.dmg}/Crychic.dmg";
            }
          ];
        }
        .${stdenvNoCC.hostPlatform.parsed.kernel.name};
    };

    meta = {
      description = "Crychic Matrix client";
      license = lib.licenses.agpl3Plus;
      mainProgram = "crychic";
      platforms = lib.platforms.linux ++ lib.platforms.darwin ++ lib.platforms.windows;
    };
  })
