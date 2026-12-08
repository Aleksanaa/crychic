{
  lib,
  stdenvNoCC,
  buildGoModule,
  pkgsBuildBuild,
  # Release build: no store references, runs outside Nix.
  forDistribution ? false,
}:

# CGO is off, so Go cross-compiles without a C toolchain.
(buildGoModule.override {
  stdenv = stdenvNoCC;
  inherit (pkgsBuildBuild) go;
})
  (finalAttrs: {
    pname = "crychic-unwrapped";
    version = "0.1.0";

    __structuredAttrs = true;

    src = lib.fileset.toSource {
      root = ../.;
      fileset = lib.fileset.unions [
        ../cmd
        ../internal
        ../go.mod
        ../go.sum
      ];
    };

    vendorHash = "sha256-Bsn+iT2iaH7zU3VSwV/ugphSUKq/+ynIdP0mhnzUKak=";

    subPackages = [ "cmd/crychic" ];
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
    ];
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
      appID = "moe.aleksana.crychic";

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
    };

    meta = {
      description = "Crychic Matrix client";
      license = lib.licenses.agpl3Plus;
      mainProgram = "crychic";
      platforms = lib.platforms.linux ++ lib.platforms.darwin ++ lib.platforms.windows;
    };
  })
