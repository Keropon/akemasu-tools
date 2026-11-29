// FindRefs2.java - find xrefs to multiple addresses and decompile each referencing function
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.Function;
import ghidra.program.model.listing.Instruction;
import ghidra.program.model.listing.Listing;
import ghidra.program.model.symbol.Reference;
import ghidra.program.model.symbol.ReferenceIterator;

import java.io.PrintWriter;
import java.util.LinkedHashSet;
import java.util.Set;

public class FindRefs2 extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        if (args.length < 2) { println("usage: FindRefs2.java <outfile> <addr1> [<addr2>...]"); return; }
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        Listing listing = currentProgram.getListing();
        Set<Function> funcs = new LinkedHashSet<Function>();
        for (int k = 1; k < args.length; k++) {
            long a = Long.decode(args[k]);
            Address addr = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(a);
            println("xrefs to " + addr + ":");
            ReferenceIterator it = currentProgram.getReferenceManager().getReferencesTo(addr);
            while (it.hasNext()) {
                Reference r = it.next();
                Address from = r.getFromAddress();
                Function f = listing.getFunctionContaining(from);
                println("  " + from + " -> " + (f != null ? f.getName() + " @" + f.getEntryPoint() : "no-func"));
                if (f != null) funcs.add(f);
                // also follow the instruction's operand refs (data refs)
                Instruction insn = listing.getInstructionAt(from);
                if (insn != null) {
                    Reference[] refs = insn.getReferencesFrom();
                    for (Reference rr : refs) {
                        Function f2 = listing.getFunctionContaining(rr.getToAddress());
                        if (f2 != null && f2 != f) funcs.add(f2);
                    }
                }
            }
        }
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        for (Function f : funcs) {
            DecompileResults res = decomp.decompileFunction(f, 120, monitor);
            w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " ===== */");
            if (res.decompileCompleted()) w.println(res.getDecompiledFunction().getC());
            else w.println("/* decompile failed: " + res.getErrorMessage() + " */");
            w.println();
        }
        decomp.dispose();
        w.close();
        println("WROTE " + args[0] + " funcs=" + funcs.size());
    }
}