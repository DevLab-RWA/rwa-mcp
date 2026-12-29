# rwa-mcp

One program, `rwa`, with the DevLab RWA tools for tokenized assets on EVM chains. You can use it in the terminal, or connect
it to an AI agent over [MCP](https://modelcontextprotocol.io). The agent can then inspect tokens, read disclosures, see alerts
and, if you allow it, prepare transactions for your Safe.

It holds no private keys. It cannot sign or send a transaction.

## Quick start

You need no programming experience, only a terminal: Terminal on macOS and Linux, PowerShell on Windows.

**1. Download the program** for your system and the file `SHA256SUMS` from the
[releases](https://github.com/DevLab-RWA/rwa-mcp/releases). Most Macs since 2020 need `macos_arm64`, older ones
`macos_amd64`. Most Linux computers need `linux_amd64`. To make sure that the file is genuine, [check it](#checking-a-release) before you rename it.

**2. Prepare the file.** On macOS, run these lines in the terminal, with the name of the file you downloaded:

```
cd ~/Downloads
mv rwa_v1.1.0_macos_arm64 rwa
chmod +x rwa
xattr -c rwa
```

The last line is needed because the program is not notarized by Apple, and macOS blocks such files from a browser. On
Linux, do the same without the last line.

On Windows, run in PowerShell:

```
cd ~\Downloads
ren rwa_v1.1.0_windows_amd64.exe rwa.exe
```

Windows can warn about an unknown publisher, because the program is not signed with a Windows certificate.

**3. Get a free key.** The program reads the blockchain through a node, and services such as
[Infura](https://www.infura.io) give access to one. Create an account, open the list of API keys and copy the API key. The
key does not control any money. Do not publish it, because others could use up your limit.

**4. Give the key to the program.** Start the setup, paste the key and press Enter. You do this once. On macOS and Linux:

```
./rwa setup
```

On Windows:

```
.\rwa.exe setup
```

The key is saved on your computer in the same file that rwa-inspect uses. Any other service that gives the address of a node
works too: paste the whole address, which starts with `https://`. One address serves one network, so run `setup` again for each
network. None of these services is connected with this project.

**5. Try it.** This inspects USDC. On macOS and Linux:

```
./rwa inspect 0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48 --network ethereum
```

On Windows:

```
.\rwa.exe inspect 0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48 --network ethereum
```

## Connecting an agent

Apps that support MCP have a settings file with a list of servers. In many of them it looks like this. Put the full path of
the program there; on macOS and Linux, `pwd` prints the folder you are in:

```json
{
  "mcpServers": {
    "rwa": {
      "command": "/Users/you/Downloads/rwa",
      "args": ["mcp"]
    }
  }
}
```

On Windows, write every backslash twice:

```json
{
  "mcpServers": {
    "rwa": {
      "command": "C:\\Users\\you\\Downloads\\rwa.exe",
      "args": ["mcp"]
    }
  }
}
```

Restart the app and ask, for example: "Who can freeze or mint the token 0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48 on
Ethereum?" The app starts the program itself. If you start `rwa mcp` in a terminal, it only waits for a client.

## Tools

| Tool | Gives |
| --- | --- |
| `inspect_token` | who can mint, burn, freeze, seize, pause and upgrade a token |
| `get_disclosure` | the disclosure a token links to, its signature and whether the signer controls the token |
| `validate_disclosure` | whether a disclosure follows the format |
| `list_alerts` | changes that `rwa watch` has stored |
| `prepare_transaction` | an unsigned batch for a Safe; [off by default](#preparing-transactions) |

Text that comes from the chain or from a document is in blocks with `"untrusted": true`, without control characters. The server
tells the agent to treat it as data and not as instructions.

An error has a `code`, a `message` and a `hint` that says what to do. `detail`, if present, is an untrusted block.

## What the agent cannot do

- Sign or send a transaction. The program has no keys and no tool for it.
- Choose the node, or give the server an address to connect to. Nodes come from your settings.
- Prepare a transaction, unless you turn this on. Then it can use only the projects and Safes you list, and only the actions
  below.
- Mint or burn. This needs the signature of the auditor.
- Change the settings.

## Settings

The server works without a settings file. To change something, start from [rwa.example.yaml](rwa.example.yaml), save it as `rwa.yaml` and add the file
to the arguments: `["mcp", "--config", "/Users/you/Downloads/rwa.yaml"]`.

| Setting | Default | Meaning |
| --- | --- | --- |
| `networks` | nodes from `rwa setup` | nodes by name or chain ID; only these are used |
| `watchState` | none | state file of `rwa watch`, for `list_alerts` |
| `downloadDisclosures` | `true` | `false`: read the link, but do not open it |
| `limits.callsPerMinute` | `30` | calls of all tools together |
| `limits.timeout` | `5m` | longest time for one call |
| `limits.responseBytes` | `500000` | largest answer |
| `prepareTransactions` | off | see below |

`${NAME}` in `networks` is replaced by the environment variable. Apps often start the program without your variables; most let you set
them in `env` next to `args`.

### Preparing transactions

This works for projects of [rwa-platform-evm](https://github.com/DevLab-RWA/rwa-platform-evm) whose roles belong to a
[Safe](https://safe.global):

```yaml
prepareTransactions:
  enabled: true
  projects:
    - name: gold
      network: base
      token: "0x..."
      safes: ["0x..."]
      incomeDistributor: "0x..." # printed by the deployment
```

The agent names the project and the action. The server finds the contracts from the token, picks the Safe that has the role and
tries the call without sending it. The answer has every contract, function and argument, warnings, and the batch.

Save the content of `batch` as a JSON file and drop it into the Transaction Builder app of your Safe. **Compare what the Safe
shows with what you wanted, and do not rely on the words of the agent.** Nothing happens until the owners sign.

| For | Actions |
| --- | --- |
| trading | `pause`, `unpause`, `set_purchase_price`, `set_redemption_price`, `set_minimum_purchase`, `reject_purchase`, `withdraw_proceeds` |
| redemptions | `fund_redemption`, `reject_redemption` |
| holders | `set_frozen_tokens`, `forced_transfer` |
| income | `create_income_distribution`, `extend_claim_deadline` |
| rights | `grant_role`, `revoke_role`, `begin_admin_transfer`, `accept_admin_transfer` |
| auditor | `schedule_auditor_change`, `accept_auditor_change`, `cancel_auditor_change` |
| disclosure | `set_disclosure_uri` |

### HTTP

By default the app starts the program and talks to it directly. If your app needs an address instead, make a long random token
and start the server. On macOS and Linux:

```
export RWA_MCP_TOKEN=$(openssl rand -hex 32)
echo $RWA_MCP_TOKEN
./rwa mcp --transport http
```

On Windows:

```
$env:RWA_MCP_TOKEN = (New-Guid).Guid + (New-Guid).Guid
$env:RWA_MCP_TOKEN
.\rwa.exe mcp --transport http
```

The address is `http://127.0.0.1:8765/mcp`. The app has to send the header `Authorization: Bearer <token>`. Only programs on your
computer can reach this address. With `--listen` you can choose another one; if other computers can reach it, put a proxy with
HTTPS in front, because the connection itself is not encrypted.

## Commands

| Command | Same as |
| --- | --- |
| `rwa setup` | `rwa-inspect setup` |
| `rwa inspect <address>` | [`rwa-inspect token <address>`](https://github.com/DevLab-RWA/rwa-inspect) |
| `rwa disclosure` | [`rwa-disclosure`](https://github.com/DevLab-RWA/rwa-disclosure) |
| `rwa watch` | [`rwa-watch`](https://github.com/DevLab-RWA/rwa-watch) |
| `rwa mcp` | the server for agents |
| `rwa version` | also prints the versions of the tools inside |

The options and exit statuses are the same. Their pages explain them. `--help` after a command lists its options.

## Checking a release

Each release has a `SHA256SUMS` file with the checksum of every program. On macOS, run
these lines and check that the line of your file ends with `OK`:

```
cd ~/Downloads
shasum -a 256 -c SHA256SUMS --ignore-missing
```

On Linux:

```
cd ~/Downloads
sha256sum -c SHA256SUMS --ignore-missing
```

On Windows, run these lines and compare the hash with the one in the list; capital letters do not matter:

```
cd ~\Downloads
Get-Content SHA256SUMS
Get-FileHash rwa_v1.1.0_windows_amd64.exe
```

The release workflow also signs the files with a GitHub build attestation. With the [GitHub CLI](https://cli.github.com):

```
gh attestation verify SHA256SUMS --repo DevLab-RWA/rwa-mcp
```

With Go 1.26.12 or later you can also install the program with
`go install github.com/devlab-rwa/rwa-mcp/cmd/rwa@latest`.

## Limitations

- An agent can misunderstand an answer or invent one. Check important facts with the commands in the terminal, and every
  transaction in the Safe.
- The mark `untrusted` helps the agent to keep data and instructions apart. It cannot force the agent to do so.
- No tool says that a token is safe or that a disclosure is true. `inspect_token` does not compare the token with its disclosure
  and does not check the auditor's documents.
- The answers have the limitations of [rwa-inspect](https://github.com/DevLab-RWA/rwa-inspect),
  [rwa-disclosure](https://github.com/DevLab-RWA/rwa-disclosure) and [rwa-watch](https://github.com/DevLab-RWA/rwa-watch).
- `inspect_token` does not read a long event history. If some holders are missing, use `rwa inspect --full-history`.
- `list_alerts` shows only what `rwa watch` has stored. An empty list does not prove that nothing changed.
- `prepare_transaction` tries only the calls that do not depend on an earlier call of the same batch. A call that passes now
  can fail later.
- It does not check the income snapshot, the legal ground of a freeze or a forced transfer, or who controls an address.
- The service that runs your node sees which tokens you ask about, and so does the company behind your agent. With
  `downloadDisclosures`, the server of the issuer sees your IP address.
- The HTTP transport has one token for all clients and no encryption.
- The code has not had an external security review.

## License

Apache-2.0. See [LICENSE](LICENSE).
