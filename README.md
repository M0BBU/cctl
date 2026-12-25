# cctl

`cctl` is a small set of tools to run a self-hosted kubernetes cluster. It's built
on top of `kubeadm`.

The design follows the design of other self-hosted kubernetes distributions
(Talos, etc..) where there is a small agent running on every single host that
exposes an API to perform certain actions (such as initializing the first node
or joining a new node).
