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
              install -m 0644 ${flannelManifest} manifests/flannel.yaml
            ''
          );
        };

        # `nix run .#release -- v0.1.0` tags origin/main and pushes the tag,
        # which starts .github/workflows/release.yml.
        apps.release = {
          type = "app";
          program = toString (
            pkgs.writeShellScript "release" ''
              set -eu
              version=''${1:?usage: nix run .#release -- v0.1.0}
              case $version in
              v[0-9]*.[0-9]*.[0-9]*) ;;
              *)
                echo "release: version must look like v0.1.0" >&2
                exit 1
                ;;
              esac
              if [ -n "$(git status --porcelain)" ]; then
                echo "release: commit or stash your changes first" >&2
                exit 1
              fi
              git fetch --quiet origin main
              if [ "$(git rev-parse HEAD)" != "$(git rev-parse origin/main)" ]; then
                echo "release: HEAD isn't origin/main, push it first" >&2
                exit 1
              fi
              ${pkgs.go}/bin/go test ./...
              git tag "$version"
              git push origin "$version"
              echo "Watch the release build at https://github.com/M0BBU/cctl/actions"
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
            ko
            fluxcd
          ];

          # Static binaries, and lets `GOOS=linux go build` work from macOS
          # (mkShell sets CC, which would otherwise turn cgo on).
          env.CGO_ENABLED = "0";
        };
      }
    );
}
