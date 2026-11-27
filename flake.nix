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

        # Upstream's manifest, committed as is so `go build` can embed it.
        # To bump it: change the version, clear the hash, and paste in the
        # one nix prints.
        flannelManifest = pkgs.fetchurl {
          url = "https://github.com/flannel-io/flannel/releases/download/v0.28.11/kube-flannel.yml";
          hash = "sha256-vJ5UYsjQnuedW/Kc79njGm2hCfvevDWMypV9TqAygTM=";
        };
      in
      {
        # `nix run .#update-manifests`, from the repo root.
        apps.update-manifests = {
          type = "app";
          program = toString (
            pkgs.writeShellScript "update-manifests" ''
              install -m 0644 ${flannelManifest} cmd/cctl/manifests/flannel.yaml
            ''
          );
        };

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
