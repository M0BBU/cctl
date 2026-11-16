{
  description = "cctl dev shell";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs =
    { nixpkgs, flake-utils, ... }:
    flake-utils.lib.eachDefaultSystem (
      system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
      in
      {
        devShells.default = pkgs.mkShell {
          packages = with pkgs; [
            go
            gopls
            golangci-lint
            delve
            buf
            protoc-gen-go
            protoc-gen-connect-go
            kubectl
          ];

          # Static binaries, and lets `GOOS=linux go build` work from macOS
          # (mkShell sets CC, which would otherwise turn cgo on).
          env.CGO_ENABLED = "0";
        };
      }
    );
}
