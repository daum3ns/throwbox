# How Throwbox protects you

Claude has full control inside a box. The box is the fence.

```mermaid
flowchart LR
    subgraph pc["Your computer"]
        you["You"]
        subgraph box["Box (virtual machine)"]
            claude["Claude, git, apt, pip ..."]
        end
        filter{"Filter for<br>this box"}
        network["libvirt network<br>throwbox0"]
        home["Your computer, home<br>network, other boxes"]
    end
    internet(["Internet"])
    you -- "throwbox attach<br>(SSH over vsock)" --> claude
    claude -- "all traffic" --> filter
    filter -- "open ports" --> network --> internet
    filter -. "always blocked" .-> home
```

## The network

- **A filter** decides what a box may reach. It belongs to libvirt and runs on
  your computer, so not even root in the box can change it.
- **Always blocked:** your computer, your home network, other boxes, and IPv6.
  Opening a port does not change that.
- **`throwbox attach`** does not use the network. It runs over vsock, a direct
  line between a virtual machine and its host.

The filter knows ports, not websites. **A box can send everything inside it to
any server on the internet**, so do not give it files that must stay secret.

## Files

- The box sees only its inbox and outbox, nothing else on your computer.
- The inbox is read-only. Your computer enforces that.
- The outbox comes from an unsupervised box. Look at files before you run them.

## Your login

- The token is stored in the keychain of your desktop. A box gets it when Claude
  starts, and keeps it only in memory.
- Claude can read it there. If you suspect a leak, revoke it in your Claude
  account. Deleting the box or `throwbox logout` is not enough.
- Your SSH keys and settings never reach a box.

## The page

Only your computer can reach it, and only the browser window that Throwbox
opened. It can run a fixed list of Throwbox commands.

## What remains

- Members of the `libvirt` group can control all virtual machines, which is
  almost as powerful as being root. That includes every program you run.
- A box is as strong a fence as KVM and QEMU. Keep your system up to date.
