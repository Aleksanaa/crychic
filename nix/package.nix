{ self, ... }:
{
  perSystem =
    {
      pkgs,
      crychicRuntime,
      ...
    }:
    {
      packages.default = pkgs.buildGoModule {
        pname = "crychic";
        version = "0.1.0";
        src = pkgs.lib.cleanSourceWith {
          src = self;
          filter =
            path: type:
            let
              base = baseNameOf path;
            in
            !(
              base == "refs"
              || base == "draft"
              || base == ".direnv"
              || base == "result"
              || (base == "crychic" && type == "regular")
            );
        };

        vendorHash = "sha256-hxNDyqPREIktM89xtbi9ovO2TzSd//JC30PSQtt5joM=";

        subPackages = [ "cmd/crychic" ];
        tags = [
          "goolm"
          "sqlite_fts5"
        ];
        env.CGO_ENABLED = "0";

        nativeBuildInputs = pkgs.lib.optionals crychicRuntime.isLinux [
          pkgs.makeWrapper
        ];

        postInstall = pkgs.lib.optionalString crychicRuntime.isLinux ''
          wrapProgram $out/bin/crychic \
            --prefix LD_LIBRARY_PATH : "${crychicRuntime.libPath}"
        '';

        meta = with pkgs.lib; {
          description = "Crychic Matrix client";
          license = licenses.agpl3Plus;
          mainProgram = "crychic";
        };
      };
    };
}
