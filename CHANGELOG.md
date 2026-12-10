# Changelog

## Antimony v0.4.0

### General Changes

- New labs get an instance name of the form `sb-3f9c2a1b7d4e`, without the topology name, so their containers are now named like `clab-sb-3f9c2a1b7d4e-r1`. The lab's page shows its instance name. Labs created before keep theirs.
- The server can now deploy [netlab](https://netlab.tools/) topologies. A topology is a containerlab or a netlab topology. Creating a topology through the API now needs its `type`, `containerlab` or `netlab`, and the type can't be changed afterward. When a lab of a netlab topology is created, netlab generates the containerlab topology the lab deploys, and every deployment runs netlab's start and stop phases around it, so netlab configures the nodes. The editor doesn't support netlab topologies yet.
- netlab is on by default and turned off with `deployment.netlab.enabled: false`. While it's on, the server needs netlab installed. netlab runs code from the topologies on the server, so with the [topology policy](https://antimony.run/docs/deployment/topology-policy/) on, only admins can create labs of netlab topologies. It needs a netlab with `netlab up --phase` ([ipspace/netlab#4313](https://github.com/ipspace/netlab/pull/4313)) and doesn't work with clabernetes yet, so a server on clabernetes has to turn it off.
- The server image now comes with netlab and Ansible, so Docker deployments and the desktop app can use netlab topologies without installing anything. The image grows to about 1 GB, which is about 130 MB more to download.
- Labs on Docker now get their [management subnets](https://antimony.run/docs/deployment/configuration/#deploymentmgmt) when they're created and keep them until they're deleted, so their addresses no longer change between deployments. The ranges now limit how many labs there can be instead of how many run at the same time, and creating a lab fails once all subnets are taken. A topology that sets its own subnets has to keep them outside the ranges.
- A lab's definition, as the API returns it, is now the containerlab topology the lab deploys instead of a copy of its topology's definition. For a containerlab topology, that's the topology's definition with the lab's instance name and management network. For a netlab topology, it's the containerlab topology that netlab generated.
- Deleting a topology, or the collection it's in, now also deletes its definition and bind files, which used to stay behind in the storage directory. Creating a topology that fails no longer leaves files behind either.
- At startup, the server now deletes the files of topologies that don't exist anymore, also the ones earlier versions left behind. If you switch to another database, for example from PostgreSQL to SQLite, and keep the same storage directory, this deletes the files of all topologies the new database doesn't have, see [Configuration](https://antimony.run/docs/deployment/configuration/#database).

## Antimony v0.3.0 - Editor Tabs and the containerlab Library

### General Changes

- The topology editor now opens topologies and bind files in tabs. A single click previews a file, a double click or a change keeps its tab open. The graph of each tab keeps its zoom and position, also when switching to the dashboard and back.
- Unsaved changes in the editor are kept in the browser, also over a reload, so opening another file no longer asks to discard them. Only closing a tab with unsaved changes asks first.
- The editor's warning that the last deployment of a topology failed now appears and disappears as soon as a deployment ends, without reloading the page.
- An open lab stays open on the dashboard when switching to the editor and back.
- Clicking a collection in the editor opens its overview in a tab, with its topologies and running labs. The arrow next to it still expands it.
- The editor lists the topologies and files you opened last when no tab is open, and a link to a topology that doesn't exist anymore now says so instead of showing the last open tab.
- The server now runs containerlab itself instead of its command line tool, for labs on Docker and on Kubernetes with clabernetes. Containerlab's log still shows up in the lab's log, and topologies still can't read the server's environment variables, now on Kubernetes too. Labs on Kubernetes now need [clabernetes 0.11](https://antimony.run/docs/deployment/clabernetes/) or newer.
- The server image is now based on Alpine instead of containerlab's image, so it no longer contains containerlab's command line tool.
- The topology schema now comes from the containerlab version the server deploys with, instead of being downloaded from containerlab's `main` branch at startup. The `schemaUrl` and `schemaFallback` settings are gone.
- The [topology policy](https://antimony.run/docs/deployment/topology-policy/) no longer blocks environment variables such as `${NAME}`, since topologies can't read the server's secrets through them anymore.
- Destroying a lab on Docker now removes its management network, which used to stay behind and keep its addresses taken. Deployed again, the lab gets the same addresses if they're still free. Deleting a lab removes a network that an earlier version left behind.
- Filtering labs by date on SQLite now gives the same labs whatever UTC offset the dates are sent with.
- Picking a collection right after opening the dialog of a topology no longer gets undone, so the topology is moved.

## Antimony v0.2.0 - Light Mode and Lab Improvements

This update brings a light mode to the interface, a [separate management network](https://antimony.run/docs/deployment/configuration/#deploymentmgmt) for every lab and a long list of fixes for labs on Docker and on Kubernetes with [clabernetes](https://antimony.run/docs/deployment/clabernetes/). The server and the interface now also live in [one repository](https://github.com/antimony-team/antimony), together with the [documentation](https://antimony.run/docs/).

### General Changes

- Added a light mode to the interface, along with a button to switch between the two ([#3](https://github.com/antimony-team/antimony/issues/3)).
- Every lab now gets its own [management network](https://antimony.run/docs/deployment/configuration/#deploymentmgmt), so labs deployed at the same time no longer get clashing addresses ([#8](https://github.com/antimony-team/antimony/issues/8)).
- Lab names now use the topology name as prefix by default, so labs of different topologies can have the same name ([#4](https://github.com/antimony-team/antimony/issues/4)).
- Labs can now be filtered by topology in the [lab grid](https://antimony.run/docs/manual/dashboard/#the-lab-grid).
- [Terminals](https://antimony.run/docs/manual/lab-view/#terminals) can now be opened in full screen and in a separate tab ([#4](https://github.com/antimony-team/antimony/issues/4)).
- Nodes now keep their links when they are restarted.
- Failed labs can now be deployed again, and failed and inactive labs can be deleted from the [lab view](https://antimony.run/docs/manual/lab-view/) ([#4](https://github.com/antimony-team/antimony/issues/4)).
- Added a context menu to the labs in the [lab grid](https://antimony.run/docs/manual/dashboard/#the-lab-grid).
- Typing anywhere in the dashboard now starts a search.
- Dates are now shown in the user's locale throughout the interface.
- Labs with config and bind files can now be deployed on [clabernetes](https://antimony.run/docs/deployment/clabernetes/), which gets them as a config map ([#5](https://github.com/antimony-team/antimony/issues/5)).
- Upgraded clabernetes to version [0.10.1](https://github.com/srl-labs/clabernetes/releases/tag/v0.10.1).
- Added the `sshNamespace` field to the [kinds config](https://antimony.run/docs/deployment/configuration/#node-kinds-kindsconfyml) to set the network namespace a node runs SSH in, so nodes such as Cisco XRd become ready ([#7](https://github.com/antimony-team/antimony/issues/7)).
- Added a [comparison with the Containerlab apps](https://antimony.run/docs/getting-started/why-antimony/) to the README and the documentation.

### Security

- Secret environment variables are no longer visible to subprocesses.
- Socket namespaces of a lab are now only accessible to its participants.
- Node statistics are now only sent to users with access to the node's lab.
- Lab control buttons are now hidden from users without access to the lab.
- Archive uploads can no longer overwrite another topology's files.
- Bind file updates and deletions now require the correct topology.
- Lab, collection and instance names are now sanitised properly, and validated in the interface as well.

### Bug Fixes

- Failed labs are now destroyed right away and no longer show an uptime ([#8](https://github.com/antimony-team/antimony/issues/8)).
- Labs that never ran no longer show as deployed, and labs are no longer flagged as inactive by mistake.
- Labs can no longer end before they start.
- Terminals can no longer be opened on nodes that aren't ready, and the server denies such requests as well.
- Fixed several race conditions when opening, resizing and closing terminals.
- Fixed node restarts on clabernetes.
- Fixed [packet capture on clabernetes](https://antimony.run/docs/deployment/clabernetes/#traffic-capture-on-clabernetes).
- Resizing a clabernetes terminal while it closes no longer crashes the server.
- Containerlab's event listener now restarts after a failure.
- Nodes whose containers were removed no longer stay running.
- Docker log streaming no longer drops log lines longer than 64 KB.
- Docker container statistics are now always read from the correct cgroup, also on systemd nodes.
- Nodes linked to themselves now choose a free interface.
- Removing the last link now also removes the links key from the topology.
- Fixed a topology sometimes not being saved, so that a lab deployed right after showed the wrong topology ([#6](https://github.com/antimony-team/antimony/issues/6)).
- Moving a topology no longer overwrites the currently open one.
- Renaming a bind file directory now only renames its children.
- Fixed the download YAML button for topologies.
- Fixed keybinds in the YAML editor.
- Deleting a group with nodes inside now works properly.
- Fixed the SSH command not being escaped properly.
- The credits window now shows the correct version.
- Fixed the styling of alerts and popups.

### QoL Improvements

- Merged the server and the interface into [one repository](https://github.com/antimony-team/antimony).
- The save button in the editor toolbar is now always visible, also on narrow screens ([#4](https://github.com/antimony-team/antimony/issues/4)).
- Improved accessibility throughout the interface.
- [Unsafe topologies](https://antimony.run/docs/deployment/topology-policy/) now show a clear message explaining why they can't be deployed.
- Read-only topologies are now shown as such in the editor.
- Non-admins can now add topologies to any collection they can write to.
- IP addresses are now shown consistently, without the prefix length.

## Antimony v0.1.0 - First Release

- First public release of Antimony. See the [release](https://github.com/antimony-team/antimony/releases/tag/v0.1.0).
