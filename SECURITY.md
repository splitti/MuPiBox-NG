# Security policy

Do not publish security vulnerabilities, credentials, personal information,
private network addresses or device logs in a public GitHub issue.

Report suspected vulnerabilities privately through GitHub's private
vulnerability reporting feature when it is available for this repository.
Otherwise contact the project privately using the official contact channel
on [mupibox.de](https://mupibox.de).

Include the affected MuPiBox NG version, a minimal reproduction using
synthetic data, the security impact and any suggested mitigation. Never
include live access tokens or user media. Coordinate disclosure with the
maintainer. This policy does not authorize access to other users' devices
or production infrastructure.

Prefer the latest official stable device release. Consult the release
notes and official documentation for supported versions and updates.


## Initial device access

The DietPi installation profiles deliberately retain the public initial
password `mupibox`, Dropbear SSH and SSH password authentication for
headless setup compatibility. This is not a private credential or a
recommended permanent password. Change the initial root/dietpi passwords
after setup. Keep SSH on a trusted local network; do not forward its port
to the Internet. Prefer a VPN for remote access. The Wi-Fi example
contains no real network credentials.
