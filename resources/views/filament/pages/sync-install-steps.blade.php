{{-- Settings → Shop software sync in the client panel: how to connect the shop PC. --}}
<ol class="list-decimal space-y-3 ps-5 text-sm text-gray-700 dark:text-gray-300">
    <li>
        <span class="font-medium text-gray-950 dark:text-white">Give your billing software's developer our specification.</span>
        Ask us for the "Local API for the EcomVision Sync Agent" document. Their software sends its products,
        stock and customers to the agent on the same PC, and gets your web orders from it. They need no
        address or key from you: the agent always answers at http://127.83.66.1:8766/ecom/v1 and signs in
        to your store itself.
    </li>
    <li>
        <span class="font-medium text-gray-950 dark:text-white">Create a setup code</span>
        with <span class="font-medium">Create agent setup code</span> above, and copy it. It is shown only
        once and works like a password.
    </li>
    <li>
        <span class="font-medium text-gray-950 dark:text-white">Download the installer</span>
        from <span class="font-medium">Download the agent</span> below (there is one for Windows 10 or 11, and
        one for Windows 7 or 8.1), and run it on the PC that runs your billing software. It asks only for the
        setup code, then checks it can reach your store before it installs. If Windows shows "Windows
        protected your PC", choose <span class="font-medium">More info → Run anyway</span>.
    </li>
    <li>
        <span class="font-medium text-gray-950 dark:text-white">Check it is syncing.</span>
        The agent starts with Windows and syncs every 5 minutes. Within a few minutes the status below
        shows <span class="font-medium">Syncing</span>. If it shows a problem, the errors say what went wrong.
        To remove it, use Windows' <span class="font-medium">Apps &amp; features</span>.
    </li>
</ol>
