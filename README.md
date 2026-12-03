# peth

A CLI that adds an Ethereum wallet to [Pinchtab](https://github.com/pinchtab/pinchtab) browser automation. One Go binary, no Node, no wallet extension to click through.

| | |
|---|---|
| **Language** | Go 1.26 |
| **Binary size** | ~7 MB (stripped) |
| **Tests** | 629 test cases, 81% coverage |
| **Dependencies** | decred secp256k1, golang.org/x/crypto, golang.org/x/term |

## Why

Wallet extensions like MetaMask want a human to click "Approve". That makes dApps hard to drive from a script, an agent or CI. peth puts its own wallet in the page and lets you approve requests from the command line.

## How it works

- `peth start` launches Pinchtab with a small Chrome extension. The extension injects an EIP-1193 provider into every page before the page's own scripts run, and announces it through EIP-6963, so wallet pickers (RainbowKit, ConnectKit, Web3Modal) list "peth".
- Keys stay on disk in Web3 Secret Storage (v3, scrypt) files. They never enter the browser.
- Read-only calls (`eth_call`, `eth_getBalance` and so on) go from the extension straight to the chain's RPC URL.
- Requests that need a key (`personal_sign`, `eth_signTypedData_v4`, `eth_sendTransaction`, chain switches) wait in the page until you run `peth dapp approve`, or reject them with `--reject`.
- Every other browser command passes through to `pinchtab` unchanged.

## Requirements

- [Pinchtab](https://github.com/pinchtab/pinchtab) v0.15 or later on your `PATH`
- Chrome or Chromium (Pinchtab manages it)
- For `devchain`: `anvil` (Foundry) or Hardhat

`peth start` runs `pinchtab config set security.allowEvaluate true`, because peth answers wallet requests through Pinchtab's evaluate endpoint. Any client of that Pinchtab server can then run JavaScript in the page.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/charkala/peth/main/install.sh | bash
```

The script checks the download against the release's `checksums.txt`. Or [download a binary](https://github.com/charkala/peth/releases/latest), or build it:

```bash
git clone https://github.com/charkala/peth.git
cd peth
make build    # bin/peth
```

## Quick start

```bash
peth start
peth wallet import trader "test test test ... junk"   # or: peth wallet create trader
peth wallet use trader
peth chain switch optimism
peth nav https://app.example.xyz
peth dapp connect              # clicks "Connect Wallet", then picks peth in the modal
peth snap                      # find refs
peth fill e12 "1.0"
peth click e15
peth dapp approve              # signs and sends what the page asked for
peth assert tx 0x... --status success
```

Wallet commands that sign ask for the keystore password, or read it from `PETH_PASSWORD`.

## Commands

### Browser (Pinchtab passthrough)

```bash
peth nav <url>             # navigate, then show the active wallet and chain to the page
peth snap                  # accessibility snapshot
peth click <ref>
peth type <ref> <text>
peth fill <ref> <text>
peth press <key>
peth hover <ref>
peth scroll <ref>
peth select <ref> <value>
peth text
peth tabs
peth screenshot            # ss still works
peth eval <expression>
peth health
```

Any command peth doesn't know goes to `pinchtab` as is.

### Wallet

```bash
peth wallet create <name>                 # random key
peth wallet import <name> <key|mnemonic>  # hex key or BIP-39 phrase (m/44'/60'/0'/0/0)
peth wallet list
peth wallet use <name>
peth wallet sign <name> <message>         # EIP-191 personal_sign; 0x... is read as hex
```

### Chain

```bash
peth chain list
peth chain switch <name|id>               # also tells an open dApp (chainChanged)
peth chain add --name local --rpc http://127.0.0.1:8545 --chain-id 31337
```

Built in: Ethereum, Optimism, Polygon, Arbitrum, Base, Avalanche, BSC, zkSync, Linea, Sepolia and other testnets, and Hardhat/Anvil on 127.0.0.1:8545.

### Transactions

```bash
peth tx send --to 0x... --value 0.1              # EIP-1559 when the chain supports it
peth tx send --to 0x... --value 0.1 --dry-run    # estimate gas only
peth tx send --to 0x... --value 0.1 --gas-strategy fast
peth token approve --token 0x... --spender 0x... --amount 1000000
```

### dApps

```bash
peth dapp connect [--ref e7]     # find and click the connect button, pick peth, sign a SIWE message if asked
peth dapp pending                # list requests waiting for the wallet
peth dapp approve                # answer them (waits up to --timeout 30s)
peth dapp approve --max-fee 0.01 # refuse transactions that could pay more than 0.01 ETH in fees
peth dapp approve --reject       # reject them
peth wait --event "Transfer(address,address,uint256)" --contract 0x... --timeout 30s
```

### Assertions (exit 1 on failure)

```bash
peth assert balance 0x... --gte 1.0
peth assert tx <hash> --status success
peth assert chain --id 10
```

### Lifecycle

```bash
peth start [--headless] [--port 9867]   # pinchtab server with the peth extension
peth stop
peth update                             # self-update, checked against checksums.txt
```

### Dev chains

```bash
peth devchain start --tool anvil
peth devchain snapshot
peth devchain revert <id>
peth devchain fund <address> 100
peth devchain stop
```

### Global flags

```bash
--host     Pinchtab host (default: localhost)
--port     Pinchtab port (default: 9867)
--token    Bearer token (or PINCHTAB_TOKEN; PINCHTAB_URL overrides host and port)
```

## Scripts

Each step runs the peth command it names, so a script does what typing the commands would.

```yaml
# swap.yaml
name: swap
steps:
  - nav: https://app.example.xyz
  - connect-wallet:          # peth dapp connect
  - chain: optimism          # peth chain switch optimism
  - fill:
      ref: e12
      text: "1.0"
  - click: e15
  - approve-tx:              # peth dapp approve --max-fee 0.01
      max-gas: "0.01"
  - assert:                  # peth assert balance 0x... --gte 1.0
      type: balance
      address: "0x..."
      gte: "1.0"
```

```bash
peth run swap.yaml
```

## Layout

```
cmd/peth/         CLI entry, passthrough, web3 subcommands
internal/
  client/         Pinchtab HTTP client
  wallet/         v3 keystore, BIP-39/32 import, EIP-191 signing
  ethcrypto/      keccak, secp256k1 signing, EIP-55, EIP-712 hashing
  chain/          chain registry, custom chains
  tx/             transaction building, EIP-1559/legacy signing, gas, ERC-20, assertions
  dapp/           embedded browser extension, connect flow, request approval
  script/         YAML workflow runner
  event/          contract event listener
  lifecycle/      Pinchtab process management
  update/         self-update from GitHub releases
testutil/         shared test helpers
```

## Development

```bash
make build          # stripped binary
make test
make test-race
make cover-check    # fails under 80%
make dist           # release binaries and checksums.txt
```

See [TDD.md](TDD.md) for the workflow and testing conventions.

## License

MIT
