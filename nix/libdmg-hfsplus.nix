{
  lib,
  stdenv,
  fetchFromGitHub,
  cmake,
  zlib,
  bzip2,
  openssl,
  lzfse,
}:

stdenv.mkDerivation {
  pname = "libdmg-hfsplus";
  version = "0.5-unstable-2026-12-07";

  src = fetchFromGitHub {
    owner = "mozilla";
    repo = "libdmg-hfsplus";
    rev = "fa1f1561cad074f5bd75811d3914a4d6191679e1";
    hash = "sha256-BrPxi3AP0NigDAQO9EdQ01XHzeLHUmS78rMgYqxYdoc=";
  };

  nativeBuildInputs = [ cmake ];
  buildInputs = [
    zlib
    bzip2
    openssl
    lzfse
  ];

  meta = {
    description = "Tools that write HFS+ volumes and Apple disk images without macOS";
    homepage = "https://github.com/mozilla/libdmg-hfsplus";
    license = lib.licenses.gpl3Only;
    mainProgram = "dmg";
    platforms = lib.platforms.unix;
  };
}
