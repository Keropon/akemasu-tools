// DecompileOne.java - decompile specific functions by address (for the script VM)
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.Function;
import ghidra.program.model.listing.FunctionManager;

import java.io.PrintWriter;

public class DecompileOne extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        if (args.length < 2) { println("usage: DecompileOne.java <outfile> <addr1> [<addr2>...]"); return; }
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        FunctionManager fm = currentProgram.getFunctionManager();
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        for (int k = 1; k < args.length; k++) {
            long a = Long.decode(args[k]);
            Address addr = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(a);
            Function f = fm.getFunctionAt(addr);
            if (f == null) { w.println("/* no function at " + addr + " */"); continue; }
            w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " size=" + + f.getBody().getNumAddresses()*1 + " ===== */");
            DecompileResults res = decomp.decompileFunction(f, 180, monitor);
            if (res.decompileCompleted()) w.println(res.getDecompiledFunction().getC());
            else w.println("/* decompile failed: " + res.getErrorMessage() + " */");
            w.println();
        }
        decomp.dispose();
        w.close();
        println("WROTE " + args[0]);
    }
}